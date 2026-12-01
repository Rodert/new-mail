package smtpserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/mail"
	"strings"
	"time"

	"github.com/emersion/go-sasl"
	smtplib "github.com/emersion/go-smtp"
	"github.com/rodert/new-mail/internal/model"
	"github.com/rodert/new-mail/internal/relay"
	"github.com/rodert/new-mail/internal/security"
	"gorm.io/gorm"
)

type Backend struct {
	DB              *gorm.DB
	Relay           *relay.Service
	MaxMessageBytes int64
	MaxRecipients   int
}

func (b *Backend) NewSession(conn *smtplib.Conn) (smtplib.Session, error) {
	return &Session{backend: b, conn: conn}, nil
}

type Session struct {
	backend       *Backend
	conn          *smtplib.Conn
	credential    *model.Credential
	authenticated bool
	from          string
	recipients    []string
	mailReceived  bool
}

func (s *Session) AuthMechanisms() []string {
	return []string{sasl.Plain, sasl.Login}
}

func (s *Session) Auth(mechanism string) (sasl.Server, error) {
	switch strings.ToUpper(mechanism) {
	case sasl.Plain:
		return sasl.NewPlainServer(s.authenticate), nil
	case sasl.Login:
		return &loginServer{authenticate: s.authenticate}, nil
	default:
		return nil, smtplib.ErrAuthUnknownMechanism
	}
}

func (s *Session) authenticate(identity string, username string, password string) error {
	if identity != "" && !strings.EqualFold(identity, username) {
		return smtplib.ErrAuthFailed
	}
	var credential model.Credential
	if err := s.backend.DB.Where("username = ? AND enabled = ?", strings.TrimSpace(username), true).First(&credential).Error; err != nil {
		return smtplib.ErrAuthFailed
	}
	if !security.CheckPassword(credential.PasswordHash, password) {
		return smtplib.ErrAuthFailed
	}
	s.credential = &credential
	s.authenticated = true
	return nil
}

func (s *Session) Mail(from string, _ *smtplib.MailOptions) error {
	if !s.authenticated || s.credential == nil {
		return smtplib.ErrAuthRequired
	}
	rawFrom := strings.TrimSpace(from)
	from = normalizeAddress(rawFrom)
	if from == "" && rawFrom != "" && rawFrom != "<>" {
		return smtpError(553, smtplib.EnhancedCode{5, 1, 7}, "invalid sender address")
	}
	if !relay.AddressesAllowed(s.credential.SenderAllowlist, from) {
		return smtpError(550, smtplib.EnhancedCode{5, 7, 1}, fmt.Sprintf("sender %s is not authorized for this credential", from))
	}
	s.from = from
	s.recipients = nil
	s.mailReceived = true
	return nil
}

func (s *Session) Rcpt(to string, _ *smtplib.RcptOptions) error {
	if !s.authenticated || s.credential == nil {
		return smtplib.ErrAuthRequired
	}
	if !s.mailReceived {
		return smtpError(503, smtplib.EnhancedCode{5, 5, 1}, "MAIL FROM is required")
	}
	if len(s.recipients) >= s.backend.MaxRecipients {
		return smtpError(452, smtplib.EnhancedCode{4, 5, 3}, "recipient limit exceeded")
	}
	to = normalizeAddress(to)
	if to == "" {
		return smtpError(553, smtplib.EnhancedCode{5, 1, 3}, "invalid recipient address")
	}
	s.recipients = append(s.recipients, to)
	return nil
}

func (s *Session) Data(reader io.Reader) error {
	if !s.authenticated || s.credential == nil {
		return smtplib.ErrAuthRequired
	}
	if !s.mailReceived || len(s.recipients) == 0 {
		return smtpError(503, smtplib.EnhancedCode{5, 5, 1}, "MAIL FROM and at least one RCPT TO are required")
	}
	message, err := io.ReadAll(io.LimitReader(reader, s.backend.MaxMessageBytes+1))
	if err != nil {
		return err
	}
	if int64(len(message)) > s.backend.MaxMessageBytes {
		return smtpError(552, smtplib.EnhancedCode{5, 3, 4}, fmt.Sprintf("message exceeds %d bytes", s.backend.MaxMessageBytes))
	}
	claimed, err := s.backend.Relay.ClaimCredential(s.credential)
	if err != nil {
		return err
	}
	if !claimed {
		return smtpError(452, smtplib.EnhancedCode{4, 7, 0}, "credential daily sending limit reached")
	}

	result := s.backend.Relay.Send(context.Background(), s.credential, s.from, s.recipients, message)
	if result.Err != nil && !result.Ambiguous {
		s.backend.Relay.ReleaseCredential(s.credential.ID)
	}
	status := "sent"
	errMessage := ""
	if result.Err != nil {
		if result.Ambiguous {
			status = "ambiguous"
		} else {
			status = "failed"
		}
		errMessage = result.Err.Error()
	}
	subject := extractSubject(message)
	logEntry := model.SendLog{
		CredentialID:   s.credential.ID,
		ChannelID:      result.ChannelID,
		FromAddress:    s.from,
		RecipientsJSON: relay.RecipientsJSON(s.recipients),
		Subject:        subject,
		MessageSize:    int64(len(message)),
		Status:         status,
		ErrorMessage:   errMessage,
		SentAt:         time.Now().UTC(),
	}
	if err := s.backend.DB.Create(&logEntry).Error; err != nil {
		log.Printf("store SMTP send log: %v", err)
	}
	if result.Err != nil {
		return result.Err
	}
	s.Reset()
	return nil
}

func (s *Session) Reset() {
	s.from = ""
	s.recipients = nil
	s.mailReceived = false
}

func (s *Session) Logout() error {
	s.Reset()
	return nil
}

type loginServer struct {
	authenticate func(identity, username, password string) error
	username     string
	step         int
}

func (s *loginServer) Next(response []byte) ([]byte, bool, error) {
	switch s.step {
	case 0:
		s.step++
		if response == nil {
			return []byte("Username:"), false, nil
		}
		s.username = string(response)
		return []byte("Password:"), false, nil
	case 1:
		s.step++
		if response == nil {
			return nil, false, errors.New("missing password")
		}
		return nil, true, s.authenticate("", s.username, string(response))
	default:
		return nil, true, errors.New("authentication already completed")
	}
}

func normalizeAddress(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "<>" {
		return ""
	}
	value = strings.TrimPrefix(value, "<")
	value = strings.TrimSuffix(value, ">")
	parsed, err := mail.ParseAddress(value)
	if err != nil {
		return ""
	}
	value = parsed.Address
	if strings.ContainsAny(value, "\r\n<> ") {
		return ""
	}
	at := strings.LastIndex(value, "@")
	if at < 1 || at == len(value)-1 {
		return ""
	}
	return value[:at] + "@" + strings.ToLower(value[at+1:])
}

func smtpError(code int, enhanced smtplib.EnhancedCode, message string) error {
	return &smtplib.SMTPError{Code: code, EnhancedCode: enhanced, Message: message}
}

func extractSubject(message []byte) string {
	parsed, err := mail.ReadMessage(bytes.NewReader(message))
	if err != nil {
		return ""
	}
	return parsed.Header.Get("Subject")
}
