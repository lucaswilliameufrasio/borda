package hub

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/lucaswilliameufrasio/borda/internal/secret"
)

const noticeBodyLimit = 16 * 1024

var templateKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*(?:\.[a-z][a-z0-9-]*)*$`)
var localePattern = regexp.MustCompile(`^[a-z]{2}(?:-[A-Z]{2})?$`)

// pendingNotice is one text published after the hub has stored the observation.
// The idempotency key fingerprints the observation and does not carry the gateway address.
type pendingNotice struct {
	key   string
	title string
	text  string
}

type noticeConfig struct {
	enabled     bool
	messagesURL string
	channel     string
	template    string
	locale      string
	vault       secret.Record
}

type noticeFile struct {
	Enabled  *bool         `json:"enabled"`
	BaseURL  string        `json:"base_url"`
	Channel  string        `json:"channel"`
	Template string        `json:"template"`
	Locale   string        `json:"locale"`
	Vault    secret.Record `json:"vault"`
}

type noticePayload struct {
	Channel  string     `json:"channel"`
	Template string     `json:"template"`
	Locale   string     `json:"locale,omitempty"`
	Data     noticeData `json:"data"`
}

type noticeData struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

func newNoticeClient() *http.Client {
	return &http.Client{
		Timeout: 4 * time.Second,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (store *Store) loadNotices() error {
	body, err := os.ReadFile(store.noticeFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(body) > noticeBodyLimit {
		return errors.New("notices.json: arquivo grande demais")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var file noticeFile
	if err := decoder.Decode(&file); err != nil {
		return errors.New("notices.json: o arquivo não é JSON")
	}
	var extra struct{}
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("notices.json: o arquivo não é JSON")
	}
	if file.Enabled == nil {
		return errors.New("notices.json: informe enabled")
	}
	if !*file.Enabled {
		store.notices = &noticeConfig{}
		return nil
	}
	messagesURL, err := noticeMessagesURL(file.BaseURL)
	if err != nil {
		return err
	}
	channel := strings.TrimSpace(file.Channel)
	if channel != "discord" && channel != "telegram" {
		return errors.New("notices.json: o canal é discord ou telegram")
	}
	template := strings.TrimSpace(file.Template)
	if len(template) < 2 || len(template) > 80 || !templateKeyPattern.MatchString(template) {
		return errors.New("notices.json: informe o modelo, como ops.notice")
	}
	locale := strings.TrimSpace(file.Locale)
	if locale != "" && !localePattern.MatchString(locale) {
		return errors.New("notices.json: o locale é pt-BR ou outro código curto")
	}
	if err := validateNoticeVault(file.Vault); err != nil {
		return err
	}
	store.notices = &noticeConfig{
		enabled:     true,
		messagesURL: messagesURL,
		channel:     channel,
		template:    template,
		locale:      locale,
		vault:       file.Vault,
	}
	return nil
}

func noticeMessagesURL(base string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(base))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return "", errors.New("notices.json: informe a URL base, sem usuário nem senha")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", errors.New("notices.json: informe a URL base, sem usuário nem senha")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" || strings.Trim(parsed.Path, "/") != "" {
		return "", errors.New("notices.json: informe a URL base, sem caminho")
	}
	return parsed.Scheme + "://" + parsed.Host + "/v1/messages", nil
}

func validateNoticeVault(record secret.Record) error {
	parsed, err := url.Parse(strings.TrimSpace(record.APIURL))
	if err != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return errors.New("notices.json: informe a URL do cofre, sem usuário nem senha")
	}
	if !tokenPattern.MatchString(record.ProjectID) || !tokenPattern.MatchString(record.Environment) {
		return errors.New("notices.json: informe o projeto e o ambiente do cofre")
	}
	if record.Kind == secret.KindCiphera {
		if record.SecretName != "" || !tokenPattern.MatchString(record.SecretKey) {
			return errors.New("notices.json: informe a chave do segredo no Ciphera")
		}
		return nil
	}
	if record.Kind == secret.KindInfisical {
		if record.SecretKey != "" || !tokenPattern.MatchString(record.SecretName) {
			return errors.New("notices.json: informe o nome do segredo no Infisical")
		}
		return nil
	}
	return errors.New("notices.json: o cofre do aviso é ciphera ou infisical")
}

func pathChangeNotice(routerID string, snapshot Snapshot, next pathObservation, at time.Time) pendingNotice {
	material := next.Gateway + "\n" + next.InterfaceName + "\n" + strconv.Itoa(next.Distance)
	return pendingNotice{
		key:   noticeKey("path", routerID, material, at),
		title: "Troca de caminho",
		text:  pathChangeText(snapshot) + seenAtText(at),
	}
}

func pathChangeText(snapshot Snapshot) string {
	subject := noticeLabel(snapshot.Name, "O caminho ativo")
	iface := "sem interface"
	distance := 0
	if snapshot.ActiveRoute != nil {
		distance = snapshot.ActiveRoute.Distance
		iface = noticeLabel(snapshot.ActiveRoute.InterfaceName, "sem interface")
	}
	check := "A checagem não está configurada."
	if snapshot.Check != nil {
		check = "A checagem não responde."
		if snapshot.Check.Responding {
			check = "A checagem responde."
		}
	}
	reserve := "Não há reserva no ar."
	if snapshot.Reserve != nil && snapshot.Reserve.Running {
		reserve = "A reserva " + noticeLabel(snapshot.Reserve.InterfaceName, "sem nome") + " está no ar."
	}
	return subject + " passou para " + iface + ", distância " + strconv.Itoa(distance) + ". " + check + " " + reserve
}

func noticeLabel(value string, fallback string) string {
	if value == "" || strings.ContainsAny(value, "@<>\r\n\t") {
		return fallback
	}
	return value
}

func noticeKey(prefix string, routerID string, material string, at time.Time) string {
	sum := sha256.Sum256([]byte(material))
	stamp := at.UTC().Format("20060102T150405Z")
	key := prefix + "-" + routerID + "-" + hex.EncodeToString(sum[:8]) + "-" + stamp
	if len(key) > 255 {
		return key[:255]
	}
	return key
}

// publishNotices posts after the snapshot is already stored.
// A missing key or a failed response leaves the snapshot and the history intact.
func (store *Store) publishNotices(ctx context.Context, routerID string, notices []pendingNotice) {
	if store.notices == nil || !store.notices.enabled || len(notices) == 0 || store.keeper == nil {
		return
	}
	applicationKey, err := store.keeper.ReadUnlocked(ctx, routerID, store.notices.vault)
	if err != nil || applicationKey == "" {
		return
	}
	for _, notice := range notices {
		if err := store.postNotice(ctx, applicationKey, notice); err != nil {
			return
		}
	}
}

func (store *Store) postNotice(ctx context.Context, applicationKey string, notice pendingNotice) error {
	payload := noticePayload{
		Channel:  store.notices.channel,
		Template: store.notices.template,
		Locale:   store.notices.locale,
		Data: noticeData{
			Title: notice.title,
			Text:  notice.text,
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, store.notices.messagesURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+applicationKey)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Idempotency-Key", notice.key)
	request.Header.Set("User-Agent", "borda")
	client := store.noticeClient
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return errors.New("notice was not accepted")
	}
	return nil
}
