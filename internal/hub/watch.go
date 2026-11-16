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
var macPattern = regexp.MustCompile(`^[0-9A-F]{2}(?::[0-9A-F]{2}){5}$`)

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

func (store *Store) noteWatch(routerID string, name string, username string, reading routeros.Reading) ([]pendingNotice, error) {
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
	loginNotices, loginDirty := store.noteLoginsLocked(routerID, name, username, reading)
	versionNotices, versionDirty := store.noteVersionLocked(routerID, name, reading)
	if loginDirty || versionDirty {
		if err := store.saveNoticeStateLocked(); err != nil {
			return nil, err
		}
	}
	return append(loginNotices, versionNotices...), nil
}

func (store *Store) noteLoginsLocked(routerID string, name string, username string, reading routeros.Reading) ([]pendingNotice, bool) {
	logins := reading.Logins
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
	devices := routeros.DevicesFrom(reading)
	reader, readerKnown := readerAddress(username, reading.Sessions)
	notices := make([]pendingNotice, 0)
	migrated := false
	for _, login := range logins {
		fingerprint := loginFingerprint(login)
		if known[fingerprint] {
			continue
		}
		if known[legacyLoginFingerprint(login)] {
			known[fingerprint] = true
			memory.Seen = append(memory.Seen, fingerprint)
			migrated = true
			continue
		}
		if len(notices) == maxNewLogins {
			break
		}
		known[fingerprint] = true
		memory.Seen = append(memory.Seen, fingerprint)
		notices = append(notices, loginNotice(routerID, name, username, login, devices, reader, readerKnown, store.clock()))
	}
	if len(notices) == 0 && !migrated {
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
		notice := firmwareNotice(routerID, name, previous, current, reading.Packages, at)
		notice.text = notice.text + seenAtText(at)
		notices = append(notices, notice)
	}
	if current.Latest != "" && current.Latest != current.Installed && current.Latest != previous.Latest {
		notice := availableUpdateNotice(routerID, name, current.Installed, current.Latest, at)
		notice.text = notice.text + seenAtText(at)
		notices = append(notices, notice)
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
	kind := "ok"
	if login.Failed {
		kind = "fail"
	}
	return kind + "\n" + login.Time + "\n" + login.User + "\n" + login.Via + "\n" + login.Source
}

func legacyLoginFingerprint(login routeros.Login) string {
	if login.Failed {
		return ""
	}
	return login.Time + "\n" + login.User + "\n" + login.Via
}

func capLogins(seen []string) []string {
	if len(seen) <= maxRememberedLogins {
		return seen
	}
	return seen[len(seen)-maxRememberedLogins:]
}

func loginNotice(routerID string, name string, username string, login routeros.Login, devices []routeros.Device, reader string, readerKnown bool, at time.Time) pendingNotice {
	subject := noticeLabel(name, "O roteador")
	title := "Acesso ao roteador"
	action := "o usuário " + login.User + " entrou por " + login.Via
	if login.Failed {
		title = "Falha de acesso"
		action = "falha de entrada do usuário " + login.User + " por " + login.Via
	}
	text := subject + ": " + action + " às " + login.Time + " no relógio do roteador, " + loginSourceText(login, devices) + "."
	text = text + originClause(login, username, reader, readerKnown)
	return pendingNotice{
		key:   noticeKey("login", routerID, loginFingerprint(login), at),
		title: title,
		text:  text,
	}
}

func loginSourceText(login routeros.Login, devices []routeros.Device) string {
	source := displaySource(login.Source)
	if source == "" {
		return "sem endereço de origem no log"
	}
	device, found := deviceAt(devices, source)
	if !found {
		return "a partir de " + source
	}
	name := noticeLabel(device.Name, "")
	mac := ""
	if macPattern.MatchString(device.MAC) {
		mac = device.MAC
	}
	if name != "" && mac != "" {
		return "a partir de " + source + " (" + name + ", MAC " + mac + ")"
	}
	if name != "" {
		return "a partir de " + source + " (" + name + ")"
	}
	if mac != "" {
		return "a partir de " + source + " (MAC " + mac + ")"
	}
	return "a partir de " + source
}

func originClause(login routeros.Login, username string, reader string, readerKnown bool) string {
	if !readerKnown || displaySource(login.Source) == "" || displaySource(login.Source) != reader {
		return ""
	}
	if !login.Failed && login.User == username && strings.EqualFold(login.Via, "ssh") {
		return " Esse endereço é o da sessão que fez esta leitura."
	}
	return " Esse endereço é o da máquina que fez esta leitura."
}

func readerAddress(username string, sessions []routeros.Session) (string, bool) {
	if username == "" {
		return "", false
	}
	seen := map[string]struct{}{}
	only := ""
	for _, session := range sessions {
		if session.User != username || !strings.EqualFold(session.Via, "ssh") {
			continue
		}
		address := displaySource(session.Address)
		if address == "" {
			continue
		}
		if _, found := seen[address]; found {
			continue
		}
		seen[address] = struct{}{}
		only = address
	}
	if len(seen) != 1 {
		return "", false
	}
	return only, true
}

func deviceAt(devices []routeros.Device, address string) (routeros.Device, bool) {
	var chosen routeros.Device
	found := false
	for _, device := range devices {
		if device.Address != address {
			continue
		}
		if !found || (chosen.Name == "" && device.Name != "") {
			chosen = device
			found = true
		}
	}
	return chosen, found
}

func displaySource(value string) string {
	if value == "" || len(value) > 64 || strings.ContainsAny(value, " \t\r\n@<>") {
		return ""
	}
	return value
}

func seenAtText(at time.Time) string {
	return " Visto às " + at.UTC().Format("02/01 15:04 UTC") + "."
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
