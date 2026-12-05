// Command cloudrix runs the Cloudrix panel.
//
//	cloudrix                       start the panel
//	cloudrix admin create -u NAME  create a sudo admin (password from CLOUDRIX_ADMIN_PASSWORD or prompt)
//	cloudrix admin passwd -u NAME  set a new password for an existing admin
//	cloudrix backup FILE           write a consistent copy of the database
//	cloudrix node run              run the node agent (Xray + sing-box, synced with the panel)
//	cloudrix node status           print the agent's last sync state
//	cloudrix node dns DOMAIN IP    point DOMAIN at IP in Cloudflare (CLOUDFLARE_API_TOKEN)
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/k9032431-cmd/cloudrix/internal/api"
	"github.com/k9032431-cmd/cloudrix/internal/auth"
	"github.com/k9032431-cmd/cloudrix/internal/config"
	"github.com/k9032431-cmd/cloudrix/internal/jobs"
	"github.com/k9032431-cmd/cloudrix/internal/model"
	"github.com/k9032431-cmd/cloudrix/internal/nodeagent"
	"github.com/k9032431-cmd/cloudrix/internal/store"
	"github.com/k9032431-cmd/cloudrix/web"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg := config.Load()

	if len(os.Args) > 1 {
		if err := runCommand(cfg, os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}
	if err := serve(cfg, log); err != nil {
		if errors.Is(err, errRestart) {
			log.Info("restarting to apply the restored backup")
			os.Exit(3)
		}
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

// errRestart ends serve so that main exits with a failure code and the
// service manager starts the panel again (systemd Restart=on-failure).
var errRestart = errors.New("restart requested")

func serve(cfg config.Config, log *slog.Logger) error {
	if done, err := api.ApplyPendingRestore(cfg.DatabasePath); err != nil {
		return fmt.Errorf("apply restored backup: %w", err)
	} else if done {
		log.Info("restored the database from a backup")
	}
	st, err := store.Open(cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := bootstrapAdmin(ctx, cfg, st, log); err != nil {
		return err
	}
	secret, err := jwtSecret(ctx, cfg, st)
	if err != nil {
		return err
	}

	srv := api.New(cfg, st, auth.NewIssuer(secret, cfg.TokenTTL), log, web.FS())
	restart := false
	srv.OnRestart = func() {
		restart = true
		stop()
	}
	if err := srv.Start(ctx); err != nil {
		return err
	}
	runner := &jobs.Runner{Store: st, Interval: cfg.JobsInterval, Log: log, OnChange: srv.NotifyUsersChanged}
	go runner.Run(ctx)

	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		if cfg.TLSCert != "" && cfg.TLSKey != "" {
			log.Info("cloudrix panel listening (https)", "addr", cfg.Listen, "version", api.Version)
			errc <- httpSrv.ListenAndServeTLS(cfg.TLSCert, cfg.TLSKey)
			return
		}
		log.Info("cloudrix panel listening (http)", "addr", cfg.Listen, "version", api.Version)
		errc <- httpSrv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			return err
		}
		if restart {
			return errRestart
		}
		return nil
	}
	return nil
}

// bootstrapAdmin creates the first sudo admin from env when the panel is empty.
func bootstrapAdmin(ctx context.Context, cfg config.Config, st *store.Store, log *slog.Logger) error {
	n, err := st.CountAdmins(ctx)
	if err != nil || n > 0 {
		return err
	}
	if cfg.AdminUsername == "" || cfg.AdminPassword == "" {
		log.Warn("no admins exist: set CLOUDRIX_ADMIN_USERNAME/CLOUDRIX_ADMIN_PASSWORD or run `cloudrix admin create -u NAME`")
		return nil
	}
	if err := createAdmin(ctx, st, cfg.AdminUsername, cfg.AdminPassword); err != nil {
		return fmt.Errorf("bootstrap admin: %w", err)
	}
	log.Info("created sudo admin", "username", cfg.AdminUsername)
	return nil
}

func createAdmin(ctx context.Context, st *store.Store, username, password string) error {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	return st.CreateAdmin(ctx, &model.Admin{Username: username, PasswordHash: hash, Role: model.RoleSudo})
}

// jwtSecret uses the configured secret or a random one persisted in the DB,
// so sessions survive restarts without manual setup.
func jwtSecret(ctx context.Context, cfg config.Config, st *store.Store) (string, error) {
	if cfg.JWTSecret != "" {
		return cfg.JWTSecret, nil
	}
	secret, err := st.GetSetting(ctx, "jwt_secret")
	if err == nil {
		return secret, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	secret = auth.RandomToken(48)
	return secret, st.SetSetting(ctx, "jwt_secret", secret)
}

func runCommand(cfg config.Config, args []string) error {
	if args[0] == "version" {
		fmt.Println(api.Version)
		return nil
	}
	if args[0] == "cf-zone" && len(args) == 2 {
		// the installer's «Сертификат домена» passes the zone id to acme.sh
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		zone, err := nodeagent.CloudflareZone(ctx, os.Getenv("CLOUDFLARE_API_TOKEN"), args[1])
		if err != nil {
			return err
		}
		fmt.Println(zone)
		return nil
	}
	if args[0] == "node" {
		return runNode(args[1:])
	}
	if args[0] == "backup" {
		if len(args) != 2 {
			return errors.New("usage: cloudrix backup FILE")
		}
		st, err := store.Open(cfg.DatabasePath)
		if err != nil {
			return err
		}
		defer st.Close()
		if err := st.Backup(context.Background(), args[1]); err != nil {
			return err
		}
		fmt.Println("backup written:", args[1])
		return nil
	}
	if args[0] == "mirror" {
		// `cloudrix mirror URL` sets the subscription mirror and prints its
		// secret; `cloudrix mirror off` removes it. Restart the panel after.
		if len(args) != 2 {
			return errors.New("usage: cloudrix mirror https://PROJECT.firebaseapp.com | off")
		}
		url := args[1]
		if url == "off" {
			url = ""
		}
		st, err := store.Open(cfg.DatabasePath)
		if err != nil {
			return err
		}
		defer st.Close()
		secret, err := api.SetMirror(context.Background(), st, url)
		if err != nil {
			return err
		}
		fmt.Println(secret)
		return nil
	}
	if len(args) < 2 || args[0] != "admin" || (args[1] != "create" && args[1] != "passwd") {
		return fmt.Errorf("unknown command %q (use: admin create -u NAME, admin passwd -u NAME, backup FILE, mirror URL|off, node run, version)", strings.Join(args, " "))
	}
	fs := flag.NewFlagSet("admin "+args[1], flag.ExitOnError)
	username := fs.String("u", "", "username")
	_ = fs.Parse(args[2:])
	if *username == "" {
		return fmt.Errorf("usage: cloudrix admin %s -u NAME", args[1])
	}
	password := cfg.AdminPassword
	if password == "" {
		fmt.Fprint(os.Stderr, "password: ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return err
		}
		password = strings.TrimSpace(line)
	}
	st, err := store.Open(cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()

	if args[1] == "create" {
		if err := createAdmin(ctx, st, *username, password); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return fmt.Errorf("admin %q already exists; use `cloudrix admin passwd -u %s`", *username, *username)
			}
			return err
		}
		fmt.Println("sudo admin created:", *username)
		return nil
	}

	a, err := st.GetAdminByUsername(ctx, *username)
	if err != nil {
		return fmt.Errorf("admin %q: %w", *username, err)
	}
	if a.PasswordHash, err = auth.HashPassword(password); err != nil {
		return err
	}
	a.Disabled = false
	if err := st.UpdateAdmin(ctx, a); err != nil {
		return err
	}
	fmt.Println("password updated:", *username)
	return nil
}

// runNode runs the agent on a node server (configured by the installer
// through CLOUDRIX_PANEL_URL, CLOUDRIX_NODE_ID and CLOUDRIX_NODE_SECRET).
func runNode(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: cloudrix node run | status")
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := nodeagent.ConfigFromEnv(api.Version, log)
	switch args[0] {
	case "run":
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return nodeagent.New(cfg).Run(ctx)
	case "dns":
		// cloudrix node dns DOMAIN IP — the installer points the Hysteria2
		// domain at this node; the token comes from CLOUDFLARE_API_TOKEN.
		if len(args) != 3 {
			return errors.New("usage: cloudrix node dns DOMAIN IP (token in CLOUDFLARE_API_TOKEN)")
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		zone, err := nodeagent.CloudflarePointA(ctx, os.Getenv("CLOUDFLARE_API_TOKEN"), args[1], args[2])
		if err != nil {
			return err
		}
		fmt.Println(zone) // the installer passes it to acme.sh
		return nil
	case "status":
		b, err := os.ReadFile(filepath.Join(cfg.Dir, "state.json"))
		if err != nil {
			return errors.New("the agent has not synced yet")
		}
		fmt.Println(string(b))
		return nil
	}
	return errors.New("usage: cloudrix node run | status")
}
