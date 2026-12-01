package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/emersion/go-smtp"
	"github.com/gin-gonic/gin"
	"github.com/rodert/new-mail/internal/api"
	"github.com/rodert/new-mail/internal/config"
	"github.com/rodert/new-mail/internal/model"
	"github.com/rodert/new-mail/internal/relay"
	"github.com/rodert/new-mail/internal/security"
	"github.com/rodert/new-mail/internal/smtpserver"
	webassets "github.com/rodert/new-mail/web"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

var version = "dev"

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	cfg.ApplicationVersion = version
	if cfg.DBDSN == "" {
		log.Fatal("DB_DSN is required")
	}
	database, sqlDB, err := openDatabase(cfg.DBDSN)
	if err != nil {
		log.Fatal(err)
	}
	defer sqlDB.Close()
	if err := database.AutoMigrate(
		&model.User{},
		&model.Channel{},
		&model.Credential{},
		&model.SendLog{},
		&model.ChannelUsage{},
		&model.CredentialUsage{},
		&model.Setting{},
	); err != nil {
		log.Fatalf("migrate database: %v", err)
	}

	cipher := security.NewCipher(cfg.EncryptionKey)
	relayService := relay.NewService(database, cipher)
	backend := &smtpserver.Backend{DB: database, Relay: relayService, MaxMessageBytes: cfg.MaxMessageBytes, MaxRecipients: cfg.MaxRecipients}

	gin.SetMode(gin.ReleaseMode)
	router := api.NewRouter(database, relayService, cipher, cfg)
	registerStaticFrontend(router)

	tlsConfig, err := cfg.TLSConfig()
	if err != nil {
		log.Fatal(err)
	}

	servers := make([]*smtp.Server, 0, 3)
	serverErrors := make(chan error, 8)
	startSMTP := func(address string, implicitTLS bool) {
		if address == "" {
			return
		}
		server := smtp.NewServer(backend)
		server.Addr = address
		server.Domain = cfg.SMTPDomain
		server.TLSConfig = tlsConfig
		server.AllowInsecureAuth = cfg.AllowInsecureAuth
		server.MaxMessageBytes = cfg.MaxMessageBytes
		server.MaxRecipients = cfg.MaxRecipients
		server.ReadTimeout = cfg.ReadTimeout
		server.WriteTimeout = cfg.WriteTimeout
		server.EnableSMTPUTF8 = true
		servers = append(servers, server)
		go func() {
			log.Printf("SMTP service listening on %s%s", address, tlsSuffix(implicitTLS))
			var serveErr error
			if implicitTLS {
				if tlsConfig == nil {
					log.Printf("skip implicit TLS SMTP listener %s because TLS_CERT_FILE and TLS_KEY_FILE are not configured", address)
					return
				}
				serveErr = server.ListenAndServeTLS()
			} else {
				serveErr = server.ListenAndServe()
			}
			if serveErr != nil && !errors.Is(serveErr, smtp.ErrServerClosed) {
				serverErrors <- fmt.Errorf("SMTP %s: %w", address, serveErr)
			}
		}()
	}
	startSMTP(cfg.SMTPAddr, false)
	startSMTP(cfg.SMTPStartTLSAddr, false)
	startSMTP(cfg.SMTPTLSAddr, true)

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		log.Printf("HTTP service listening on %s (version %s)", cfg.HTTPAddr, version)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrors <- fmt.Errorf("HTTP service: %w", err)
		}
	}()

	shutdown, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-serverErrors:
		log.Print(err)
	case <-shutdown.Done():
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, server := range servers {
		_ = server.Close()
	}
	if err := httpServer.Shutdown(ctx); err != nil {
		log.Printf("graceful HTTP shutdown: %v", err)
	}
}

func openDatabase(dsn string) (*gorm.DB, interface{ Close() error }, error) {
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		return nil, nil, fmt.Errorf("connect to MySQL: %w", err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		return nil, nil, fmt.Errorf("get MySQL connection pool: %w", err)
	}
	sqlDB.SetMaxOpenConns(25)
	sqlDB.SetMaxIdleConns(5)
	sqlDB.SetConnMaxLifetime(5 * time.Minute)
	for attempt := 1; attempt <= 30; attempt++ {
		if err := sqlDB.Ping(); err == nil {
			return database, sqlDB, nil
		}
		time.Sleep(2 * time.Second)
	}
	_ = sqlDB.Close()
	return nil, nil, errors.New("MySQL did not become ready within 60 seconds")
}

func registerStaticFrontend(router *gin.Engine) {
	dist, err := fs.Sub(webassets.Files, "dist")
	if err != nil {
		return
	}
	fileServer := http.FileServer(http.FS(dist))
	router.NoRoute(func(c *gin.Context) {
		requestPath := strings.TrimPrefix(c.Request.URL.Path, "/")
		if requestPath != "" && fs.ValidPath(requestPath) {
			if file, err := dist.Open(requestPath); err == nil {
				info, statErr := file.Stat()
				_ = file.Close()
				if statErr == nil && !info.IsDir() {
					fileServer.ServeHTTP(c.Writer, c.Request)
					return
				}
			}
		}
		c.Request.URL.Path = "/"
		fileServer.ServeHTTP(c.Writer, c.Request)
	})
}

func tlsSuffix(implicit bool) string {
	if implicit {
		return " with implicit TLS"
	}
	return " with optional STARTTLS"
}
