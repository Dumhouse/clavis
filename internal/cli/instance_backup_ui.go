package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/dumhouse/clavis/internal/backup"
	"github.com/dumhouse/clavis/internal/config"
)

const adminBackupUploadLimit = 256 << 20

var adminBackupPage = template.Must(template.New("backup").Parse(`<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width">
<title>Clavis instance recovery</title>
<style>
body{font:1rem/1.5 system-ui,sans-serif;max-width:48rem;margin:3rem auto;padding:0 1rem;color:#172131;background:#f7f9fc}
section{margin:1rem 0;padding:1.2rem;background:white;border:1px solid #d5deeb;border-radius:.65rem}
button,input{font:inherit;margin:.3rem 0} label{display:block} [role=alert]{color:#a12727}
</style>
<main><h1>Clavis instance recovery</h1>
<p>Full database backups include every organization. Keep the instance root key and server configuration separately.</p>
{{if .Message}}<p role="status">{{.Message}}</p>{{end}}
{{if .Error}}<p role="alert">{{.Error}}</p>{{end}}
<section><h2>Full backup</h2><form method="post"><button name="operation" value="backup">Download encrypted database</button></form></section>
<section><h2>Verify or restore</h2>
<p>Verify the archive before recovery. Stop Clavis and all workers before restoring. PostgreSQL requires an empty destination database.</p>
<form method="post" enctype="multipart/form-data">
<label>Encrypted database backup<input type="file" name="archive" accept=".clvbk,.enc" required></label>
<button name="operation" value="verify">Verify backup</button>
{{if .Restore}}
<label>Type RESTORE to replace the database <input name="confirmation" autocomplete="off"></label>
<button name="operation" value="restore">Restore database</button>
{{end}}
</form></section>
<p>Close this tool from its terminal when you finish.</p></main></html>`))

func newAdminBackupUICommand() *cobra.Command {
	var configPath string
	var allowRestore bool
	cmd := &cobra.Command{
		Use: "backup-ui", Short: "Open the local instance backup and recovery interface", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(configPath)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			ctx, expire := context.WithTimeout(ctx, 30*time.Minute)
			defer expire()
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				return err
			}
			defer func() { _ = listener.Close() }()
			var token [32]byte
			if _, err := rand.Read(token[:]); err != nil {
				return err
			}
			host := listener.Addr().String()
			origin := "http://" + host
			path := "/" + hex.EncodeToString(token[:]) + "/"
			server := &http.Server{
				Handler:           instanceBackupUI(cfg, host, path, allowRestore),
				ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 10 * time.Minute,
				IdleTimeout: 30 * time.Second,
			}
			defer func() { _ = server.Close() }()
			go func() { <-ctx.Done(); _ = server.Close() }()
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Open the private local backup interface:", origin+path)
			openBrowser(origin + path)
			if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
				return err
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "configuration file")
	cmd.Flags().BoolVar(&allowRestore, "allow-restore", false, "enable offline database restoration")
	return cmd
}

func instanceBackupUI(cfg *config.Config, host, path string, allowRestore bool) http.HandlerFunc {
	busy := make(chan struct{}, 1)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Host != host || r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		render := func(message string, err error) {
			page := struct {
				Restore bool
				Message string
				Error   string
			}{Restore: allowRestore, Message: message}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if err != nil {
				page.Error = err.Error()
				w.WriteHeader(http.StatusBadRequest)
			}
			_ = adminBackupPage.Execute(w, page)
		}
		if r.Method == http.MethodGet {
			render("", nil)
			return
		}
		if r.Method != http.MethodPost || r.Header.Get("Origin") != "http://"+host {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		select {
		case busy <- struct{}{}:
			defer func() { <-busy }()
		default:
			http.Error(w, "Another operation is in progress.", http.StatusConflict)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, adminBackupUploadLimit+(1<<20))
		if r.FormValue("operation") == "backup" && r.MultipartForm == nil {
			data, err := createInstanceBackup(r.Context(), cfg)
			if err != nil {
				render("", err)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="`+backup.FileName(time.Now())+`"`)
			_, _ = w.Write(data)
			return
		}
		if r.MultipartForm != nil {
			defer func() { _ = r.MultipartForm.RemoveAll() }()
		}
		operation := r.FormValue("operation")
		if operation != "verify" && (operation != "restore" || !allowRestore || r.FormValue("confirmation") != "RESTORE") {
			render("", fmt.Errorf("select Verify, or enable restoration and type RESTORE"))
			return
		}
		file, _, err := r.FormFile("archive")
		if err != nil {
			render("", fmt.Errorf("choose an encrypted database backup"))
			return
		}
		defer func() { _ = file.Close() }()
		data, err := io.ReadAll(io.LimitReader(file, adminBackupUploadLimit+1))
		if err != nil || len(data) > adminBackupUploadLimit {
			render("", fmt.Errorf("cannot read the archive or it exceeds the 256 MiB browser limit"))
			return
		}
		if operation == "verify" {
			summary, err := inspectInstanceBackup(r.Context(), cfg, data)
			message := "Backup verified (" + summary.Format + ")."
			if summary.Format == "sqlite" {
				message += fmt.Sprintf(" %d organizations, %d projects, %d environments, %d secrets.", summary.Orgs, summary.Projects, summary.Environments, summary.Secrets)
			}
			render(message, err)
			return
		}
		previous, err := restoreInstanceBackup(r.Context(), cfg, data)
		message := "Database restored."
		if previous != "" {
			message += " Previous SQLite database retained at " + previous + "."
		}
		render(message, err)
	}
}
