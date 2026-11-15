package hub

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/lucaswilliameufrasio/borda/internal/routeros"
)

var versionShownPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.()+ -]{0,63}$`)

const (
	maxNewLogins         = 8
	maxRememberedLogins  = 200
	noticeStateSizeLimit = 256 * 1024
)

type loginMemory struct {
	Known bool     `json:"known"`
	Seen  []string `json:"seen"`
}

type versionMemory struct {
	Known     bool   `json:"known"`
	Installed string `json:"installed"`
	Packages  string `json:"packages"`
	Latest    string `json:"latest"`
}

type noticeStateFile struct {
	Logins   map[string]loginMemory   `json:"logins"`
	Versions map[string]versionMemory `json:"versions"`
}

func (store *Store) loadNoticeState() error {
	body, err := os.ReadFile(store.noticeStatePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(body) > noticeStateSizeLimit {
		return errors.New("notice-state.json: arquivo grande demais")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var state noticeStateFile
	if err := decoder.Decode(&state); err != nil {
		return errors.New("notice-state.json: o arquivo não é JSON")
	}
	var extra struct{}
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("notice-state.json: o arquivo não é JSON")
	}
	if state.Logins == nil {
		state.Logins = map[string]loginMemory{}
	}
	if state.Versions == nil {
		state.Versions = map[string]versionMemory{}
	}
	for routerID, memory := range state.Logins {
		if !idPattern.MatchString(routerID) || len(memory.Seen) > maxRememberedLogins {
			return errors.New("notice-state.json: estado inválido")
		}
		for _, seen := range memory.Seen {
			if seen == "" || len(seen) > 256 || strings.ContainsAny(seen, "\r") {
				return errors.New("notice-state.json: estado inválido")
			}
		}
	}
	for routerID, memory := range state.Versions {
		if !idPattern.MatchString(routerID) || len(memory.Installed) > 200 || len(memory.Packages) > 2000 || len(memory.Latest) > 200 {
			return errors.New("notice-state.json: estado inválido")
		}
	}
	store.loginSeen = state.Logins
	store.versions = state.Versions
	return nil
}

func (store *Store) noteWatch(routerID string, name string, reading routeros.Reading) ([]pendingNotice, error) {
	if store.notices == nil || !store.notices.enabled {
		return nil, nil
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.loginSeen == nil {
		store.loginSeen = map[string]loginMemory{}
	}
	if store.versions == nil {
		store.versions = map[string]versionMemory{}
	}
	loginNotices, loginDirty := store.noteLoginsLocked(routerID, name, reading.Logins)
	versionNotices, versionDirty := store.noteVersionLocked(routerID, name, reading)
	if loginDirty || versionDirty {
		if err := store.saveNoticeStateLocked(); err != nil {
			return nil, err
		}
	}
	return append(loginNotices, versionNotices...), nil
}

func (store *Store) noteLoginsLocked(routerID string, name string, logins []routeros.Login) ([]pendingNotice, bool) {
	memory := store.loginSeen[routerID]
	if !memory.Known {
		seen := make([]string, 0, len(logins))
		for _, login := range logins {
			seen = append(seen, loginFingerprint(login))
		}
		memory.Known = true
		memory.Seen = capLogins(seen)
		store.loginSeen[routerID] = memory
		return nil, true
	}
	known := map[string]bool{}
	for _, seen := range memory.Seen {
		known[seen] = true
	}
	notices := make([]pendingNotice, 0)
	for _, login := range logins {
		fingerprint := loginFingerprint(login)
		if known[fingerprint] {
			continue
		}
		if len(notices) == maxNewLogins {
			break
		}
		known[fingerprint] = true
		memory.Seen = append(memory.Seen, fingerprint)
		notices = append(notices, loginNotice(routerID, name, login, store.clock()))
	}
	if len(notices) == 0 {
		return nil, false
	}
	memory.Seen = capLogins(memory.Seen)
	store.loginSeen[routerID] = memory
	return notices, true
}

func (store *Store) noteVersionLocked(routerID string, name string, reading routeros.Reading) ([]pendingNotice, bool) {
	installed := reading.IdentityVersion
	if installed == "" {
		installed = reading.UpdateInstalled
	}
	current := versionMemory{
		Known:     true,
		Installed: installed,
		Packages:  packageFingerprint(reading.Packages),
		Latest:    strings.TrimSpace(reading.UpdateLatest),
	}
	previous, seen := store.versions[routerID]
	if !seen || !previous.Known {
		store.versions[routerID] = current
		return nil, true
	}
	if previous == current {
		return nil, false
	}
	at := store.clock()
	notices := make([]pendingNotice, 0)
	if previous.Installed != current.Installed || previous.Packages != current.Packages {
		notices = append(notices, firmwareNotice(routerID, name, previous, current, reading.Packages, at))
	}
	if current.Latest != "" && current.Latest != current.Installed && current.Latest != previous.Latest {
		notices = append(notices, availableUpdateNotice(routerID, name, current.Installed, current.Latest, at))
	}
	store.versions[routerID] = current
	return notices, true
}

func (store *Store) saveNoticeStateLocked() error {
	state := noticeStateFile{Logins: store.loginSeen, Versions: store.versions}
	if state.Logins == nil {
		state.Logins = map[string]loginMemory{}
	}
	if state.Versions == nil {
		state.Versions = map[string]versionMemory{}
	}
	body, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	temporary := store.noticeStatePath + ".tmp"
	if err := os.WriteFile(temporary, body, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, store.noticeStatePath)
}

func loginFingerprint(login routeros.Login) string {
	return login.Time + "\n" + login.User + "\n" + login.Via
}

func capLogins(seen []string) []string {
	if len(seen) <= maxRememberedLogins {
		return seen
	}
	return seen[len(seen)-maxRememberedLogins:]
}

func loginNotice(routerID string, name string, login routeros.Login, at time.Time) pendingNotice {
	subject := noticeLabel(name, "O roteador")
	return pendingNotice{
		key:   noticeKey("login", routerID, loginFingerprint(login), at),
		title: "Acesso ao roteador",
		text:  subject + ": o usuário " + login.User + " entrou por " + login.Via + ".",
	}
}

func firmwareNotice(routerID string, name string, previous versionMemory, current versionMemory, packages []routeros.Package, at time.Time) pendingNotice {
	subject := noticeLabel(name, "O roteador")
	version := shownVersion(current.Installed)
	list := packageList(packages)
	text := subject + " passou para " + version + "."
	if previous.Installed == current.Installed {
		text = subject + " mudou os pacotes instalados."
	}
	if list != "" {
		text = text + " Pacotes: " + list + "."
	}
	material := current.Installed + "\n" + current.Packages
	return pendingNotice{
		key:   noticeKey("version", routerID, material, at),
		title: "Firmware instalado",
		text:  text,
	}
}

func availableUpdateNotice(routerID string, name string, installed string, latest string, at time.Time) pendingNotice {
	subject := noticeLabel(name, "O roteador")
	return pendingNotice{
		key:   noticeKey("update", routerID, latest+"\n"+installed, at),
		title: "Atualização disponível",
		text:  subject + " pode atualizar de " + shownVersion(installed) + " para " + shownVersion(latest) + ".",
	}
}

func packageFingerprint(packages []routeros.Package) string {
	sorted := sortedPackages(packages)
	parts := make([]string, 0, len(sorted))
	for _, item := range sorted {
		parts = append(parts, item.Name+"="+item.Version)
	}
	return strings.Join(parts, ",")
}

func packageList(packages []routeros.Package) string {
	sorted := sortedPackages(packages)
	parts := make([]string, 0, len(sorted))
	for _, item := range sorted {
		parts = append(parts, item.Name+" "+item.Version)
	}
	return strings.Join(parts, ", ")
}

func sortedPackages(packages []routeros.Package) []routeros.Package {
	copied := make([]routeros.Package, len(packages))
	copy(copied, packages)
	sort.Slice(copied, func(i int, j int) bool {
		if copied[i].Name == copied[j].Name {
			return copied[i].Version < copied[j].Version
		}
		return copied[i].Name < copied[j].Name
	})
	return copied
}

func shownVersion(value string) string {
	if versionShownPattern.MatchString(value) {
		return value
	}
	return "versão não identificada"
}
