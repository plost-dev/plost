package plost

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestKeysLiveOnlyInEnvFile: the Mapbox token and the Google Maps key saved on the settings pages go into the
// service's env file and nowhere in the database: not in any table, not in the database or WAL file on disk.
// MaxMind keys are not taken at all; GeoLite2 comes only from the Plost mirror.
func TestKeysLiveOnlyInEnvFile(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "maps", "seo", "notifications", "ai", "cloud")
	x.setup(t)
	env := filepath.Join(t.TempDir(), "plost.env")
	if err := os.WriteFile(env, []byte("# keys\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	x.app.cfg.EnvFile = env

	mapbox := "pk.mapbox-token-that-must-stay-in-env"
	google := "AIza" + strings.Repeat("Q", 35)
	x.call(t, "PUT", "/api/mapbox", map[string]any{"token": mapbox}, 200)
	x.call(t, "PUT", "/api/google-maps", map[string]any{"key": google}, 200)
	// Use them the way the page does afterwards, so any later write would show up too.
	x.call(t, "PUT", "/api/mapbox", map[string]any{"enabled": true}, 200)
	x.call(t, "PUT", "/api/google-maps", map[string]any{"enabled": true}, 200)
	x.call(t, "PUT", "/api/geoip", map[string]any{"account": "123456", "key": "abcdefghijklmnop_mmk"}, 400)

	got, err := os.ReadFile(env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), EnvMapboxToken+"="+mapbox+"\n") || !strings.Contains(string(got), EnvGoogleMapsKey+"="+google+"\n") {
		t.Fatalf("env file: %q", got)
	}
	if strings.Contains(string(got), "MAXMIND") {
		t.Fatalf("env file holds MaxMind keys: %q", got)
	}

	c, _ := decodeNotifications("")
	c.SMTPPassword, c.ResendKey, c.BotToken = "smtp-secret-only-env", "resend-secret-only-env", "bot-secret-only-env"
	c.Webhook, c.WebhookURL, c.WebhookSecret = true, "https://hooks.example.com/secret-token-path", "webhook-secret-only-env"
	c.AIEnabled, c.AIBaseURL, c.AIModel, c.AIAPIKey = true, "https://llm.example.com/v1", "gpt-4o-mini", "sk-ai-secret-only-env"
	x.call(t, "PUT", "/api/notifications", c, 200)

	x.addSite(t, "seo-keys.example")
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	if err != nil {
		t.Fatal(err)
	}
	pemBlock := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}))
	x.call(t, "PUT", "/api/sites/seo-keys.example/seo/settings", map[string]any{
		"provider":    "google",
		"siteUrl":     "sc-domain:seo-keys.example",
		"clientEmail": "seo-sa@project.iam.gserviceaccount.com",
		"privateKey":  pemBlock,
	}, 200)
	x.call(t, "PUT", "/api/sites/seo-keys.example/seo/settings", map[string]any{
		"provider": "bing",
		"siteUrl":  "https://seo-keys.example/",
		"apiKey":   "seo-bing-secret-only-env",
	}, 200)
	x.call(t, "PUT", "/api/sites/seo-keys.example/seo/settings", map[string]any{
		"provider":   "yandex",
		"oauthToken": "seo-yandex-secret-only-env",
	}, 200)
	x.call(t, "PUT", "/api/sites/seo-keys.example/seo/settings", map[string]any{
		"provider": "indexnow",
		"key":      "seo-indexnow-key-only-env-1234",
	}, 200)
	x.call(t, "PUT", "/api/sites/seo-keys.example/seo/settings", map[string]any{
		"provider": "baidu",
		"siteUrl":  "https://seo-keys.example",
		"token":    "seo-baidu-secret-only-env",
	}, 200)
	gotEnv, err := os.ReadFile(env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotEnv), EnvSEOConfig+"="+x.app.cfg.SEOConfig+"\n") {
		t.Fatalf("env file missing PLOST_SEO_CONFIG")
	}

	pemBody := strings.Split(strings.TrimSpace(pemBlock), "\n")[1]
	secrets := []string{
		mapbox, google, "abcdefghijklmnop_mmk",
		c.SMTPPassword, c.ResendKey, c.BotToken, c.WebhookURL, c.WebhookSecret, c.AIAPIKey, x.app.cfg.NotificationConfig,
		pemBody, "seo-bing-secret-only-env", "seo-yandex-secret-only-env", "seo-indexnow-key-only-env-1234", "seo-baidu-secret-only-env", x.app.cfg.SEOConfig,
	}
	catalog := "SELECT name FROM sqlite_master WHERE type='table'"
	if x.app.cfg.DatabaseEngine == "opendb" {
		catalog = "SELECT name FROM opendb_tables()"
	}
	tables, err := x.app.db.Query(catalog)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for tables.Next() {
		var name string
		tables.Scan(&name)
		names = append(names, name)
	}
	tables.Close()
	for _, table := range names {
		rows, err := x.app.db.Query(fmt.Sprintf("SELECT * FROM %q", table))
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			values := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range values {
				ptrs[i] = &values[i]
			}
			rows.Scan(ptrs...)
			for i, v := range values {
				text := fmt.Sprint(v)
				if b, ok := v.([]byte); ok {
					text = string(b)
				}
				for _, secret := range secrets {
					if strings.Contains(text, secret) {
						t.Errorf("table %s column %s holds a key", table, cols[i])
					}
				}
			}
		}
		rows.Close()
	}
	for _, name := range []string{"plost.db", "plost.db-wal", "plost.odb"} {
		raw, _ := os.ReadFile(filepath.Join(x.app.cfg.DataDir, name))
		for _, secret := range secrets {
			if bytes.Contains(raw, []byte(secret)) {
				t.Errorf("%s holds a key", name)
			}
		}
	}
}
