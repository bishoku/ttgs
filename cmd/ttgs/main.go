package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
	"ttgs/internal/api"
	"ttgs/internal/tempo"
)

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func number(k string, n int) int {
	v, e := strconv.Atoi(env(k, strconv.Itoa(n)))
	if e != nil || v < 1 || v > 10000 {
		log.Fatalf("invalid %s", k)
	}
	return v
}
func tempoClient(insecureSetting string) (*http.Client, error) {
	insecure, err := strconv.ParseBool(insecureSetting)
	if err != nil {
		return nil, fmt.Errorf("invalid TEMPO_TLS_INSECURE: expected true or false")
	}
	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if insecure {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // Explicit Tempo-only opt-in.
		client.Transport = transport
	}
	return client, nil
}

func main() {
	base := env("TEMPO_URL", "http://mocktempo:3200")
	u, e := url.Parse(base)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		log.Fatal("invalid TEMPO_URL")
	}
	tenant := os.Getenv("TEMPO_TENANT")
	dir := filepath.Join(env("DATA_DIR", "data"), fmt.Sprintf("%x", sha256.Sum256([]byte(tenant+"\x00"+base))))
	if e = os.MkdirAll(dir, 0700); e != nil {
		log.Fatal(e)
	}
	client, e := tempoClient(env("TEMPO_TLS_INSECURE", "false"))
	if e != nil {
		log.Fatal(e)
	}
	s := &tempo.Source{URL: base, Tenant: tenant, Token: os.Getenv("TEMPO_TOKEN"), Client: client, Rate: number("TEMPO_RATE", 50)}
	app := api.New(dir, env("UI_DIR", "ui/dist"), s, number("FETCH_WORKERS", 16))
	app.CompileWorkers = number("COMPILE_WORKERS", 4)
	app.ReplayWorkers = number("REPLAY_WORKERS", 4)
	app.ImportDir = os.Getenv("IMPORT_DIR")
	if maxMB := os.Getenv("MAX_IMPORT_MB"); maxMB != "" {
		v, err := strconv.ParseInt(maxMB, 10, 64)
		if err != nil || v < 1 {
			log.Fatal("invalid MAX_IMPORT_MB")
		}
		app.MaxImportBytes = v << 20
	}
	if script := os.Getenv("ANALYTICS_SCRIPT"); script != "" {
		app.Export = func(ctx context.Context, path string, j api.Job) error {
			cmd := exec.CommandContext(ctx, "python3", script, path)
			cmd.Stderr = os.Stderr
			return cmd.Run()
		}
		if os.Getenv("DATABASE_URL") != "" {
			adminScript := filepath.Join(filepath.Dir(script), "admin.py")
			if _, err := os.Stat(adminScript); err == nil {
				app.Purge = func(ctx context.Context, id string) error {
					cmd := exec.CommandContext(ctx, "python3", adminScript, "purge", id, "--apply")
					cmd.Stderr = os.Stderr
					return cmd.Run()
				}
			}
		}
	}
	app.Recover()
	server := &http.Server{Addr: env("LISTEN_ADDR", ":8080"), Handler: app.Handler(), ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(server.ListenAndServe())
}
