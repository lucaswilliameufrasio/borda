package hub

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lucaswilliameufrasio/borda/internal/routeros"
	"github.com/lucaswilliameufrasio/borda/internal/secret"
)

const applicationKey = "test-application-key"

type postedNotice struct {
	method string
	path   string
	header http.Header
	body   []byte
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestShouldPostAPathChangeOnlyWhenTheActivePathChanges(t *testing.T) {
	posts := &postLog{}
	messages := httptest.NewServer(posts.handler(http.StatusAccepted))
	defer messages.Close()
	vault := httptest.NewServer(vaultHandler(true))
	defer vault.Close()
	store, router := openNoticeStore(t, messages.URL, vault.URL, vault.Client(), true)
	memory := store.reader.(*routeros.Memory)
	memory.Set("edge.example", cableReading("1"))

	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	memory.Set("edge.example", cableReading("0"))
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if got := posts.list(); len(got) != 0 {
		t.Fatalf("baseline or a check-only reading posted %#v", got)
	}
	events, err := store.Events(router.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("check-only reading created %#v", events)
	}

	memory.Set("edge.example", lteReading())
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	got := posts.list()
	if len(got) != 1 {
		t.Fatalf("posts %d", len(got))
	}
	assertPathPost(t, got[0], router.ID)
	events, err = store.Events(router.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Reason != ReasonCheckFailed {
		t.Fatalf("events %#v", events)
	}
}

func TestShouldKeepHistoryWhenTheNoticeServiceFails(t *testing.T) {
	posts := &postLog{}
	messages := httptest.NewServer(posts.handler(http.StatusInternalServerError))
	defer messages.Close()
	vault := httptest.NewServer(vaultHandler(true))
	defer vault.Close()
	store, router := openNoticeStore(t, messages.URL, vault.URL, vault.Client(), true)
	memory := store.reader.(*routeros.Memory)
	memory.Set("edge.example", cableReading("1"))
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	memory.Set("edge.example", lteReading())
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if got := posts.list(); len(got) != 1 {
		t.Fatalf("posts %d", len(got))
	}
	events, err := store.Events(router.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Reason != ReasonCheckFailed {
		t.Fatalf("events %#v", events)
	}
	body, err := os.ReadFile(store.historyPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), ReasonCheckFailed) {
		t.Fatal("history file missed the path change")
	}
	if strings.Contains(string(body), applicationKey) {
		t.Fatal("history file contains the application key")
	}
}

func TestShouldStayQuietWhenNoticesAreDisabled(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notices.json"), []byte("{\"enabled\":false}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	memory := routeros.NewMemory()
	memory.Set("edge.example", cableReading("1"))
	store, err := Open(dir, secret.NewKeeper(dir, secret.NewMemoryKeyring(), nil), memory)
	if err != nil {
		t.Fatal(err)
	}
	store.noticeClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		t.Errorf("posted %s", request.URL)
		return nil, errors.New("unexpected notice")
	})
	router, err := store.Register(context.Background(), fileInput("Borda", "edge.example", "192.0.2.1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	memory.Set("edge.example", lteReading())
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "notice-state.json")); !os.IsNotExist(err) {
		t.Fatal("disabled notices wrote state")
	}
}

func TestShouldStayQuietWithoutANoticeFile(t *testing.T) {
	dir := t.TempDir()
	memory := routeros.NewMemory()
	memory.Set("edge.example", cableReading("1"))
	store, err := Open(dir, secret.NewKeeper(dir, secret.NewMemoryKeyring(), nil), memory)
	if err != nil {
		t.Fatal(err)
	}
	store.noticeClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		t.Errorf("posted %s", request.URL)
		return nil, errors.New("unexpected notice")
	})
	router, err := store.Register(context.Background(), fileInput("Borda", "edge.example", "192.0.2.1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	memory.Set("edge.example", lteReading())
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
}

func TestShouldRejectAnInvalidNoticeFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notices.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, secret.NewKeeper(dir, secret.NewMemoryKeyring(), nil), routeros.NewMemory()); err == nil {
		t.Fatal("opened a broken notices file")
	}
}

func TestShouldRejectANoticeFileThatCarriesTheKey(t *testing.T) {
	dir := t.TempDir()
	body := []byte("{\"enabled\":true,\"base_url\":\"https://avisos.example\",\"channel\":\"discord\",\"template\":\"ops.notice\",\"application_key\":\"" + applicationKey + "\"}\n")
	if err := os.WriteFile(filepath.Join(dir, "notices.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, secret.NewKeeper(dir, secret.NewMemoryKeyring(), nil), routeros.NewMemory()); err == nil {
		t.Fatal("opened a notices file that contains a key")
	}
}

func TestShouldSkipThePostWhenTheApplicationKeyIsUnreadable(t *testing.T) {
	posts := &postLog{}
	messages := httptest.NewServer(posts.handler(http.StatusAccepted))
	defer messages.Close()
	vault := httptest.NewServer(vaultHandler(false))
	defer vault.Close()
	store, router := openNoticeStore(t, messages.URL, vault.URL, vault.Client(), true)
	memory := store.reader.(*routeros.Memory)
	memory.Set("edge.example", cableReading("1"))
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	memory.Set("edge.example", lteReading())
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if got := posts.list(); len(got) != 0 {
		t.Fatalf("posted without a key: %d", len(got))
	}
	events, err := store.Events(router.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Reason != ReasonCheckFailed {
		t.Fatalf("events %#v", events)
	}
}

func TestShouldSkipThePostWhenTheRouterVaultHasNoToken(t *testing.T) {
	posts := &postLog{}
	messages := httptest.NewServer(posts.handler(http.StatusAccepted))
	defer messages.Close()
	vault := httptest.NewServer(vaultHandler(true))
	defer vault.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notices.json"), noticeDocument(messages.URL, vault.URL, true), 0o600); err != nil {
		t.Fatal(err)
	}
	memory := routeros.NewMemory()
	memory.Set("edge.example", cableReading("1"))
	store, err := Open(dir, secret.NewKeeper(dir, secret.NewMemoryKeyring(), vault.Client()), memory)
	if err != nil {
		t.Fatal(err)
	}
	router, err := store.Register(context.Background(), fileInput("Borda", "edge.example", "192.0.2.1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	memory.Set("edge.example", lteReading())
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if got := posts.list(); len(got) != 0 {
		t.Fatalf("posted without a vault token: %d", len(got))
	}
	events, err := store.Events(router.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("events %#v", events)
	}
}

func TestShouldPostALoginOnceWithTheSourceAddress(t *testing.T) {
	posts := &postLog{}
	messages := httptest.NewServer(posts.handler(http.StatusAccepted))
	defer messages.Close()
	vault := httptest.NewServer(vaultHandler(true))
	defer vault.Close()
	store, router := openNoticeStore(t, messages.URL, vault.URL, vault.Client(), true)
	memory := store.reader.(*routeros.Memory)
	memory.Set("edge.example", cableReading("1")+
		"login\t12:00:01\tuser admin logged in from 192.0.2.10 via ssh\n")
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if got := posts.list(); len(got) != 0 {
		t.Fatalf("baseline login posted %d", len(got))
	}
	memory.Set("edge.example", cableReading("1")+
		"login\t12:00:01\tuser admin logged in from 192.0.2.10 via ssh\n"+
		"login\t12:05:00\tuser admin logged in from 192.0.2.10 via winbox\n")
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	got := posts.list()
	if len(got) != 1 {
		t.Fatalf("posts %d", len(got))
	}
	var payload noticePayload
	if err := json.Unmarshal(got[0].body, &payload); err != nil {
		t.Fatal(err)
	}
	want := "Borda: o usuário admin entrou por winbox às 12:05:00 no relógio do roteador, a partir de 192.0.2.10."
	if payload.Data.Title != "Acesso ao roteador" || payload.Data.Text != want {
		t.Fatalf("payload %#v", payload)
	}
	if !strings.Contains(string(got[0].body), "192.0.2.10") || strings.Contains(got[0].header.Get("Idempotency-Key"), "192.0.2.10") {
		t.Fatal("login notice hid the source address or put it in the idempotency key")
	}
	state, err := os.ReadFile(store.noticeStatePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(state), applicationKey) {
		t.Fatal("notice state contains the application key")
	}
}

func TestShouldNameTheDeviceAndTheReadingSession(t *testing.T) {
	posts := &postLog{}
	messages := httptest.NewServer(posts.handler(http.StatusAccepted))
	defer messages.Close()
	vault := httptest.NewServer(vaultHandler(true))
	defer vault.Close()
	store, router := openNoticeStore(t, messages.URL, vault.URL, vault.Client(), true)
	memory := store.reader.(*routeros.Memory)
	memory.Set("edge.example", cableReading("1"))
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	memory.Set("edge.example", cableReading("1")+
		"lease\t192.0.2.20\tAA:BB:CC:DD:EE:FF\tphone\n"+
		"session\treader\t192.0.2.10\tssh\n"+
		"login\t12:05:00\tuser admin logged in from 192.0.2.20 via ssh\n"+
		"login\t12:07:00\tuser reader logged in from 192.0.2.10 via ssh\n"+
		"login\t12:08:00\tuser reader logged in from 192.0.2.10 via winbox\n"+
		"failure\t12:06:00\tlogin failure for user admin from 192.0.2.10 via ssh\n")
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	got := posts.list()
	if len(got) != 4 {
		t.Fatalf("posts %d", len(got))
	}
	texts := make([]string, 0, len(got))
	titles := make([]string, 0, len(got))
	for _, post := range got {
		var payload noticePayload
		if err := json.Unmarshal(post.body, &payload); err != nil {
			t.Fatal(err)
		}
		titles = append(titles, payload.Data.Title)
		texts = append(texts, payload.Data.Text)
	}
	if titles[0] != "Acesso ao roteador" || texts[0] != "Borda: o usuário admin entrou por ssh às 12:05:00 no relógio do roteador, a partir de 192.0.2.20 (phone, MAC AA:BB:CC:DD:EE:FF)." {
		t.Fatalf("device notice %s %s", titles[0], texts[0])
	}
	if titles[1] != "Acesso ao roteador" || texts[1] != "Borda: o usuário reader entrou por ssh às 12:07:00 no relógio do roteador, a partir de 192.0.2.10. Esse endereço é o da sessão que fez esta leitura." {
		t.Fatalf("session notice %s %s", titles[1], texts[1])
	}
	if titles[2] != "Acesso ao roteador" || texts[2] != "Borda: o usuário reader entrou por winbox às 12:08:00 no relógio do roteador, a partir de 192.0.2.10. Esse endereço é o da máquina que fez esta leitura." {
		t.Fatalf("machine notice %s %s", titles[2], texts[2])
	}
	if titles[3] != "Falha de acesso" || texts[3] != "Borda: falha de entrada do usuário admin por ssh às 12:06:00 no relógio do roteador, a partir de 192.0.2.10. Esse endereço é o da máquina que fez esta leitura." {
		t.Fatalf("failure notice %s %s", titles[3], texts[3])
	}
}

func TestShouldKeepAnAlreadySeenLoginWhenTheFingerprintGainsASource(t *testing.T) {
	posts := &postLog{}
	messages := httptest.NewServer(posts.handler(http.StatusAccepted))
	defer messages.Close()
	vault := httptest.NewServer(vaultHandler(true))
	defer vault.Close()
	store, router := openNoticeStore(t, messages.URL, vault.URL, vault.Client(), true)
	memory := store.reader.(*routeros.Memory)
	memory.Set("edge.example", cableReading("1"))
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	store.loginSeen[router.ID] = loginMemory{Known: true, Seen: []string{"12:00:01\nadmin\nssh"}}
	memory.Set("edge.example", cableReading("1")+
		"login\t12:00:01\tuser admin logged in from 192.0.2.10 via ssh\n"+
		"login\t12:09:00\tuser admin logged in from 192.0.2.40 via ssh\n")
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	got := posts.list()
	if len(got) != 1 {
		t.Fatalf("posts %d", len(got))
	}
	var payload noticePayload
	if err := json.Unmarshal(got[0].body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.Text != "Borda: o usuário admin entrou por ssh às 12:09:00 no relógio do roteador, a partir de 192.0.2.40." {
		t.Fatalf("payload %#v", payload)
	}
}

func TestShouldSendAtMostEightNewLoginsInOneSnapshot(t *testing.T) {
	posts := &postLog{}
	messages := httptest.NewServer(posts.handler(http.StatusAccepted))
	defer messages.Close()
	vault := httptest.NewServer(vaultHandler(true))
	defer vault.Close()
	store, router := openNoticeStore(t, messages.URL, vault.URL, vault.Client(), true)
	memory := store.reader.(*routeros.Memory)
	memory.Set("edge.example", cableReading("1"))
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	var lines strings.Builder
	lines.WriteString(cableReading("1"))
	for index := 1; index <= 9; index++ {
		lines.WriteString("login\t12:10:0" + string(rune('0'+index)) + "\tuser admin logged in from 192.0.2.10 via ssh\n")
	}
	memory.Set("edge.example", lines.String())
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if got := posts.list(); len(got) != 8 {
		t.Fatalf("first batch %d", len(got))
	}
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if got := posts.list(); len(got) != 9 {
		t.Fatalf("remaining login was not sent: %d", len(got))
	}
}

func TestShouldPostFirmwareOncePerVersion(t *testing.T) {
	posts := &postLog{}
	messages := httptest.NewServer(posts.handler(http.StatusAccepted))
	defer messages.Close()
	vault := httptest.NewServer(vaultHandler(true))
	defer vault.Close()
	store, router := openNoticeStore(t, messages.URL, vault.URL, vault.Client(), true)
	memory := store.reader.(*routeros.Memory)
	memory.Set("edge.example", versionReading("7.0", "7.0"))
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if got := posts.list(); len(got) != 0 {
		t.Fatalf("baseline version posted %d", len(got))
	}
	memory.Set("edge.example", versionReading("7.1", "7.1"))
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	got := posts.list()
	if len(got) != 1 {
		t.Fatalf("firmware posts %d", len(got))
	}
	var payload noticePayload
	if err := json.Unmarshal(got[0].body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.Title != "Firmware instalado" || payload.Data.Text != "Borda passou para 7.1. Pacotes: routeros 7.1. Visto às 16/11 03:20 UTC." {
		t.Fatalf("firmware %#v", payload)
	}
	memory.Set("edge.example", versionReading("7.1", "7.2"))
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Snapshot(context.Background(), router.ID); err != nil {
		t.Fatal(err)
	}
	got = posts.list()
	if len(got) != 2 {
		t.Fatalf("update posts %d", len(got))
	}
	if err := json.Unmarshal(got[1].body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.Title != "Atualização disponível" || payload.Data.Text != "Borda pode atualizar de 7.1 para 7.2. Visto às 16/11 03:20 UTC." {
		t.Fatalf("update %#v", payload)
	}
	for _, post := range got {
		if strings.Contains(string(post.body), "192.0.2") {
			t.Fatal("version notice contains an address")
		}
	}
}

func TestShouldRejectABrokenNoticeState(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notice-state.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, secret.NewKeeper(dir, secret.NewMemoryKeyring(), nil), routeros.NewMemory()); err == nil {
		t.Fatal("opened a broken notice state")
	}
}

func assertPathPost(t *testing.T, post postedNotice, routerID string) {
	t.Helper()
	if post.method != http.MethodPost || post.path != "/v1/messages" {
		t.Fatalf("request %s %s", post.method, post.path)
	}
	if post.header.Get("Authorization") != "Bearer "+applicationKey {
		t.Fatal("missing application key header")
	}
	key := post.header.Get("Idempotency-Key")
	if key == "" || len(key) > 255 || !strings.Contains(key, routerID) || strings.Contains(key, "192.0.2") {
		t.Fatalf("idempotency key %q", key)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(post.body, &keys); err != nil {
		t.Fatal(err)
	}
	if len(keys) != 4 {
		t.Fatalf("body keys %#v", keys)
	}
	for _, name := range []string{"channel", "template", "locale", "data"} {
		if _, ok := keys[name]; !ok {
			t.Fatalf("missing %s in %#v", name, keys)
		}
	}
	for _, forbidden := range []string{"to", "from", "message_type"} {
		if _, ok := keys[forbidden]; ok {
			t.Fatalf("body contains %s", forbidden)
		}
	}
	var payload noticePayload
	if err := json.Unmarshal(post.body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Channel != "discord" || payload.Template != "ops.notice" || payload.Locale != "pt-BR" {
		t.Fatalf("payload %#v", payload)
	}
	if payload.Data.Title != "Troca de caminho" {
		t.Fatalf("title %q", payload.Data.Title)
	}
	want := "Borda passou para lte1, distância 2. A checagem não responde. A reserva lte1 está no ar. Visto às 16/11 03:20 UTC."
	if payload.Data.Text != want {
		t.Fatalf("text %q", payload.Data.Text)
	}
	raw := string(post.body)
	for _, secret := range []string{applicationKey, "192.0.2.1", "192.0.2.9", "192.0.2.50", "from-vault"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("body contains %s", secret)
		}
	}
}

func openNoticeStore(t *testing.T, messagesURL string, vaultURL string, client *http.Client, enabled bool) (*Store, RouterView) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notices.json"), noticeDocument(messagesURL, vaultURL, enabled), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir, secret.NewKeeper(dir, secret.NewMemoryKeyring(), client), routeros.NewMemory())
	if err == nil {
		store.now = func() time.Time {
			return time.Date(2026, 11, 16, 3, 20, 0, 0, time.UTC)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	router, err := store.Register(context.Background(), cipheraInput("Borda", "edge.example", "192.0.2.1", vaultURL))
	if err != nil {
		t.Fatal(err)
	}
	return store, router
}

func noticeDocument(baseURL string, vaultURL string, enabled bool) []byte {
	payload := map[string]any{"enabled": enabled}
	if enabled {
		payload["base_url"] = baseURL
		payload["channel"] = "discord"
		payload["template"] = "ops.notice"
		payload["locale"] = "pt-BR"
		payload["vault"] = map[string]string{
			"kind":        secret.KindCiphera,
			"api_url":     vaultURL,
			"project_id":  "proj",
			"environment": "lab",
			"secret_key":  "APPLICATION_KEY",
		}
	}
	body, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return []byte("{")
	}
	return append(body, '\n')
}

func cipheraInput(name string, host string, check string, apiURL string) RegisterInput {
	return RegisterInput{
		Name:         name,
		Host:         host,
		Username:     "reader",
		CheckAddress: check,
		VaultKind:    secret.KindCiphera,
		APIURL:       apiURL,
		ProjectID:    "proj",
		Environment:  "lab",
		SecretKey:    "ROUTER_PASSWORD",
		AccessToken:  "vault-token",
	}
}

func cableReading(check string) string {
	return "identity\tExample\t7.0\n" +
		"route\t192.0.2.1\ttrue\t1\t192.0.2.1%ether1\n" +
		"address\tlte1\t192.0.2.50/32\n" +
		"lte\tlte1\ttrue\n" +
		"check\t" + check + "\n"
}

func versionReading(installed string, latest string) string {
	return "identity\tExample\t" + installed + "\n" +
		"route\t192.0.2.1\ttrue\t1\t192.0.2.1%ether1\n" +
		"package\trouteros\t" + installed + "\n" +
		"update\t" + installed + "\t" + latest + "\n" +
		"check\t1\n"
}

func lteReading() string {
	return "identity\tExample\t7.0\n" +
		"route\t192.0.2.9\ttrue\t2\t192.0.2.9%lte1\n" +
		"address\tlte1\t192.0.2.50/32\n" +
		"lte\tlte1\ttrue\n" +
		"check\t0\n"
}

func vaultHandler(includeApplicationKey bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/projects/proj/secrets/lab" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer vault-token" {
			http.Error(w, "locked", http.StatusUnauthorized)
			return
		}
		items := []map[string]string{{"key": "ROUTER_PASSWORD", "value": "from-vault"}}
		if includeApplicationKey {
			items = append(items, map[string]string{"key": "APPLICATION_KEY", "value": applicationKey})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(items)
	})
}

type postLog struct {
	mu    sync.Mutex
	posts []postedNotice
}

func (log *postLog) handler(status int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		log.mu.Lock()
		log.posts = append(log.posts, postedNotice{
			method: r.Method,
			path:   r.URL.Path,
			header: r.Header.Clone(),
			body:   body,
		})
		log.mu.Unlock()
		w.WriteHeader(status)
	})
}

func (log *postLog) list() []postedNotice {
	log.mu.Lock()
	defer log.mu.Unlock()
	copied := make([]postedNotice, len(log.posts))
	copy(copied, log.posts)
	return copied
}
