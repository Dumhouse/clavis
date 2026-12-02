package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type rotationTransport func(*http.Request) (*http.Response, error)

func (f rotationTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestAWSRotationProvider(t *testing.T) {
	var deleted []string
	s := &Service{SSOClient: &http.Client{Transport: rotationTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "iam.amazonaws.com" || !strings.HasPrefix(req.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
			t.Fatalf("unexpected IAM request: %s", req.URL)
		}
		if err := req.ParseForm(); err != nil {
			t.Fatal(err)
		}
		body := ""
		switch req.Form.Get("Action") {
		case "CreateAccessKey":
			body = "<CreateAccessKeyResponse><CreateAccessKeyResult><AccessKey><AccessKeyId>new-key</AccessKeyId><SecretAccessKey>fixture</SecretAccessKey></AccessKey></CreateAccessKeyResult></CreateAccessKeyResponse>"
		case "DeleteAccessKey":
			deleted = append(deleted, req.Form.Get("AccessKeyId"))
		default:
			t.Fatalf("unexpected IAM action: %s", req.Form.Get("Action"))
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	ctx := context.Background()
	config := `{"region":"us-east-1","user_name":"fixture","access_key":"test","secret_key":"test"}`
	old := `{"access_key_id":"old-key"}`
	created, err := s.rotateCreate(ctx, "aws", config, old)
	if err != nil || created.NewID != "new-key" {
		t.Fatalf("create IAM credential failed: %v", err)
	}
	if err := s.rotateRevokeOld(ctx, "aws", config, old, created); err != nil {
		t.Fatal(err)
	}
	if err := s.rotateRollback(ctx, "aws", config, old, created); err != nil {
		t.Fatal(err)
	}
	if strings.Join(deleted, ",") != "old-key,new-key" {
		t.Fatalf("deleted keys = %v", deleted)
	}
}

func TestWebhookRotationProvider(t *testing.T) {
	var actions []string
	s := &Service{SSOClient: &http.Client{Transport: rotationTransport(func(req *http.Request) (*http.Response, error) {
		var payload map[string]string
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(req.Header.Get("X-Clavis-Signature"), "sha256=") || payload["old_value"] != "old" {
			t.Fatal("expected signed request with the current credential")
		}
		actions = append(actions, payload["action"])
		if payload["action"] == "create" {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"value":"new"}`))}, nil
		}
		if payload["new_value"] != "new" {
			t.Fatal("expected replacement credential")
		}
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
	})}}
	ctx := context.Background()
	config := `{"url":"https://rotation.example.test","secret":"test"}`
	created, err := s.rotateCreate(ctx, "webhook", config, "old")
	if err != nil || created.Value != "new" {
		t.Fatalf("create webhook credential failed: %v", err)
	}
	if err := s.rotateRevokeOld(ctx, "webhook", config, "old", created); err != nil {
		t.Fatal(err)
	}
	if err := s.rotateRollback(ctx, "webhook", config, "old", created); err != nil {
		t.Fatal(err)
	}
	if strings.Join(actions, ",") != "create,revoke,rollback" {
		t.Fatalf("actions = %v", actions)
	}
}

func TestPostgresCredentialRotation(t *testing.T) {
	raw := os.Getenv("CLAVIS_TEST_POSTGRES")
	if raw == "" {
		t.Skip("set CLAVIS_TEST_POSTGRES to a disposable password-authenticated Postgres instance")
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		t.Fatal("CLAVIS_TEST_POSTGRES must be a Postgres URL with credentials")
	}
	port := 5432
	if u.Port() != "" {
		port, err = strconv.Atoi(u.Port())
		if err != nil {
			t.Fatal(err)
		}
	}
	password, _ := u.User.Password()
	cfg := postgresDynamicConfig{Host: u.Hostname(), Port: port, Database: strings.TrimPrefix(u.Path, "/"), Username: u.User.Username(), Password: password, SSLMode: u.Query().Get("sslmode")}
	s := &Service{}
	admin, err := s.postgresAdminClient(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	role := "clavis_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.ExecContext(ctx, "CREATE ROLE "+role+" LOGIN PASSWORD 'old-password'"); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.ExecContext(context.Background(), "DROP ROLE "+role) }()
	verify := func(password string) bool {
		login := cfg
		login.Username, login.Password = role, password
		db, err := s.postgresAdminClient(&login)
		if err != nil {
			return false
		}
		_ = db.Close()
		return true
	}
	if !verify("old-password") {
		t.Fatal("initial role login failed")
	}
	rawConfig, err := json.Marshal(map[string]any{"host": cfg.Host, "port": cfg.Port, "database": cfg.Database, "username": cfg.Username, "password": cfg.Password, "sslmode": cfg.SSLMode, "role": role})
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := s.rotateCreate(ctx, "postgres", string(rawConfig), "old-password")
	if err != nil {
		t.Fatal(err)
	}
	if verify("old-password") || !verify(rotated.Value) {
		t.Fatal("rotation did not replace the login password")
	}
	if err := s.rotateRollback(ctx, "postgres", string(rawConfig), "old-password", rotated); err != nil {
		t.Fatal(err)
	}
	if !verify("old-password") || verify(rotated.Value) {
		t.Fatal("rollback did not restore the original password")
	}
}
