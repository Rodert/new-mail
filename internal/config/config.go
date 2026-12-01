package config

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	ApplicationVersion string
	HTTPAddr           string
	DBDSN              string
	SMTPAddr           string
	SMTPStartTLSAddr   string
	SMTPTLSAddr        string
	SMTPDomain         string
	TLSCertFile        string
	TLSKeyFile         string
	AllowInsecureAuth  bool
	CookieSecure       bool
	CookieName         string
	AppSecret          []byte
	EncryptionKey      []byte
	MaxMessageBytes    int64
	MaxRecipients      int
	ReadTimeout        time.Duration
	WriteTimeout       time.Duration
}

func Load() (Config, error) {
	secret := strings.TrimSpace(os.Getenv("APP_SECRET"))
	if len(secret) < 32 {
		return Config{}, errors.New("APP_SECRET must contain at least 32 characters")
	}
	key := strings.TrimSpace(os.Getenv("APP_ENCRYPTION_KEY"))
	if len(key) < 32 {
		return Config{}, errors.New("APP_ENCRYPTION_KEY must contain at least 32 characters")
	}
	return Config{
		HTTPAddr:          envString("HTTP_ADDR", ":8080"),
		DBDSN:             strings.TrimSpace(os.Getenv("DB_DSN")),
		SMTPAddr:          envString("SMTP_ADDR", ":2525"),
		SMTPStartTLSAddr:  envString("SMTP_STARTTLS_ADDR", ":2587"),
		SMTPTLSAddr:       envString("SMTP_TLS_ADDR", ":2465"),
		SMTPDomain:        envString("SMTP_DOMAIN", "localhost"),
		TLSCertFile:       strings.TrimSpace(os.Getenv("TLS_CERT_FILE")),
		TLSKeyFile:        strings.TrimSpace(os.Getenv("TLS_KEY_FILE")),
		AllowInsecureAuth: envBool("ALLOW_INSECURE_AUTH", false),
		CookieSecure:      envBool("COOKIE_SECURE", false),
		CookieName:        envString("COOKIE_NAME", "smtp_gateway_session"),
		AppSecret:         []byte(secret),
		EncryptionKey:     normalizeKey(key),
		MaxMessageBytes:   envInt64("SMTP_MAX_MESSAGE_BYTES", 25*1024*1024),
		MaxRecipients:     int(envInt64("SMTP_MAX_RECIPIENTS", 100)),
		ReadTimeout:       time.Duration(envInt64("SMTP_READ_TIMEOUT_SECONDS", 300)) * time.Second,
		WriteTimeout:      time.Duration(envInt64("SMTP_WRITE_TIMEOUT_SECONDS", 300)) * time.Second,
	}, nil
}

func (c Config) TLSConfig() (*tls.Config, error) {
	if c.TLSCertFile == "" && c.TLSKeyFile == "" {
		return nil, nil
	}
	if c.TLSCertFile == "" || c.TLSKeyFile == "" {
		return nil, errors.New("TLS_CERT_FILE and TLS_KEY_FILE must be set together")
	}
	cert, err := tls.LoadX509KeyPair(c.TLSCertFile, c.TLSKeyFile)
	if err != nil {
		return nil, fmt.Errorf("load TLS certificate: %w", err)
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, nil
}

func envString(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func envBool(name string, fallback bool) bool {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func envInt64(name string, fallback int64) int64 {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}

func normalizeKey(value string) []byte {
	if decoded, err := base64.RawStdEncoding.DecodeString(value); err == nil && len(decoded) == 32 {
		return decoded
	}
	if decoded, err := base64.StdEncoding.DecodeString(value); err == nil && len(decoded) == 32 {
		return decoded
	}
	hash := sha256.Sum256([]byte(value))
	return hash[:]
}
