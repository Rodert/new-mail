package relay

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/mail"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-sasl"
	smtplib "github.com/emersion/go-smtp"
	"github.com/rodert/new-mail/internal/model"
	"github.com/rodert/new-mail/internal/security"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Service struct {
	db       *gorm.DB
	cipher   *security.Cipher
	random   *rand.Rand
	mu       sync.Mutex
	counters map[uint]uint64
}

type Result struct {
	ChannelID uint
	Ambiguous bool
	Err       error
}

func NewService(db *gorm.DB, cipher *security.Cipher) *Service {
	return &Service{db: db, cipher: cipher, random: rand.New(rand.NewSource(time.Now().UnixNano())), counters: make(map[uint]uint64)}
}

func (s *Service) Send(ctx context.Context, credential *model.Credential, from string, recipients []string, message []byte) Result {
	channels, err := s.candidates(from)
	if err != nil {
		return Result{Err: err}
	}
	if len(channels) == 0 {
		return Result{Err: errors.New("no enabled SMTP channel authorizes this sender")}
	}
	var failures []string
	for _, channel := range channels {
		claimed, err := s.claimChannel(channel)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", channel.Name, err))
			continue
		}
		if !claimed {
			failures = append(failures, fmt.Sprintf("%s: daily limit reached", channel.Name))
			continue
		}

		password, err := s.cipher.Decrypt(channel.PasswordCiphertext)
		if err != nil {
			s.releaseChannel(channel.ID)
			s.markChannel(channel.ID, false, err)
			failures = append(failures, fmt.Sprintf("%s: invalid stored password", channel.Name))
			continue
		}

		result := s.sendOne(ctx, channel, password, from, recipients, message)
		if result.Err == nil {
			s.markChannel(channel.ID, true, nil)
			return Result{ChannelID: channel.ID}
		}
		if result.Ambiguous {
			s.markChannel(channel.ID, true, result.Err)
			return Result{ChannelID: channel.ID, Ambiguous: true, Err: result.Err}
		}
		s.releaseChannel(channel.ID)
		s.markChannel(channel.ID, false, result.Err)
		failures = append(failures, fmt.Sprintf("%s: %v", channel.Name, result.Err))
	}
	if len(failures) == 0 {
		return Result{Err: errors.New("all SMTP channels are at their daily limit")}
	}
	return Result{Err: errors.New(strings.Join(failures, "; "))}
}

func (s *Service) Test(ctx context.Context, channel *model.Channel) error {
	password, err := s.cipher.Decrypt(channel.PasswordCiphertext)
	if err != nil {
		s.markChannel(channel.ID, false, err)
		return err
	}
	client, err := s.connect(ctx, channel)
	if err == nil && channel.Username != "" {
		err = client.Auth(sasl.NewPlainClient("", channel.Username, password))
		if err != nil {
			err = client.Auth(sasl.NewLoginClient(channel.Username, password))
		}
	}
	if client != nil {
		_ = client.Close()
	}
	s.markChannel(channel.ID, err == nil, err)
	return err
}

func (s *Service) candidates(from string) ([]model.Channel, error) {
	var channels []model.Channel
	err := s.db.Where("enabled = ?", true).Order("priority asc").Order("id asc").Find(&channels).Error
	if err != nil {
		return nil, err
	}
	filtered := channels[:0]
	for _, channel := range channels {
		if AddressesAllowed(channel.SenderAllowlist, from) {
			filtered = append(filtered, channel)
		}
	}
	channels = filtered
	var ordered []model.Channel
	for start := 0; start < len(channels); {
		end := start + 1
		for end < len(channels) && channels[end].Priority == channels[start].Priority {
			end++
		}
		group := append([]model.Channel(nil), channels[start:end]...)
		if s.routingStrategy() == "round_robin" {
			ordered = append(ordered, s.roundRobin(group)...)
		} else {
			ordered = append(ordered, s.weightedPermutation(group)...)
		}
		start = end
	}
	return ordered, nil
}

func (s *Service) routingStrategy() string {
	var setting model.Setting
	if err := s.db.First(&setting, "`key` = ?", "routing_strategy").Error; err != nil {
		return "weighted"
	}
	if setting.Value == "round_robin" {
		return "round_robin"
	}
	return "weighted"
}

func (s *Service) roundRobin(channels []model.Channel) []model.Channel {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(channels) == 0 {
		return nil
	}
	key := channels[0].Priority
	start := int(s.counters[key] % uint64(len(channels)))
	s.counters[key]++
	ordered := make([]model.Channel, 0, len(channels))
	ordered = append(ordered, channels[start:]...)
	ordered = append(ordered, channels[:start]...)
	return ordered
}

func (s *Service) weightedPermutation(channels []model.Channel) []model.Channel {
	s.mu.Lock()
	defer s.mu.Unlock()
	type weighted struct {
		channel model.Channel
		score   float64
	}
	items := make([]weighted, 0, len(channels))
	for _, channel := range channels {
		weight := channel.Weight
		if weight == 0 {
			weight = 1
		}
		score := s.random.ExpFloat64() / float64(weight)
		items = append(items, weighted{channel: channel, score: score})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].score < items[j].score })
	ordered := make([]model.Channel, 0, len(items))
	for _, item := range items {
		ordered = append(ordered, item.channel)
	}
	return ordered
}

func (s *Service) claimChannel(channel model.Channel) (bool, error) {
	today := utcDate()
	var allowed bool
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var usage model.ChannelUsage
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.ChannelUsage{ChannelID: channel.ID, UsageDate: today}).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("channel_id = ? AND usage_date = ?", channel.ID, today).First(&usage).Error; err != nil {
			return err
		}
		if channel.DailyLimit > 0 && usage.SentCount >= channel.DailyLimit {
			allowed = false
			return nil
		}
		usage.SentCount++
		allowed = true
		return tx.Save(&usage).Error
	})
	return allowed, err
}

func (s *Service) releaseChannel(channelID uint) {
	today := utcDate()
	s.db.Model(&model.ChannelUsage{}).
		Where("channel_id = ? AND usage_date = ? AND sent_count > 0", channelID, today).
		UpdateColumn("sent_count", gorm.Expr("sent_count - ?", 1))
}

func (s *Service) ClaimCredential(credential *model.Credential) (bool, error) {
	if credential.DailyLimit == 0 {
		return true, nil
	}
	today := utcDate()
	var allowed bool
	err := s.db.Transaction(func(tx *gorm.DB) error {
		usage := model.CredentialUsage{CredentialID: credential.ID, UsageDate: today}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&usage).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("credential_id = ? AND usage_date = ?", credential.ID, today).First(&usage).Error; err != nil {
			return err
		}
		if usage.SentCount >= credential.DailyLimit {
			return nil
		}
		usage.SentCount++
		allowed = true
		return tx.Save(&usage).Error
	})
	return allowed, err
}

func (s *Service) ReleaseCredential(credentialID uint) {
	today := utcDate()
	s.db.Model(&model.CredentialUsage{}).
		Where("credential_id = ? AND usage_date = ? AND sent_count > 0", credentialID, today).
		UpdateColumn("sent_count", gorm.Expr("sent_count - ?", 1))
}

func utcDate() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

func (s *Service) markChannel(channelID uint, healthy bool, err error) {
	message := ""
	if err != nil {
		message = err.Error()
		if len(message) > 2000 {
			message = message[:2000]
		}
	}
	now := time.Now().UTC()
	s.db.Model(&model.Channel{}).Where("id = ?", channelID).Updates(map[string]interface{}{
		"healthy":         healthy,
		"last_error":      message,
		"last_checked_at": now,
	})
}

func (s *Service) sendOne(ctx context.Context, channel model.Channel, password, from string, recipients []string, message []byte) Result {
	client, err := s.connect(ctx, &channel)
	if err != nil {
		return Result{Err: err}
	}
	defer client.Close()

	if channel.Username != "" {
		if err := client.Auth(sasl.NewPlainClient("", channel.Username, password)); err != nil {
			if loginErr := client.Auth(sasl.NewLoginClient(channel.Username, password)); loginErr != nil {
				return Result{Err: err}
			}
		}
	}
	if err := client.Mail(from, nil); err != nil {
		return Result{Err: err}
	}
	for _, recipient := range recipients {
		if err := client.Rcpt(recipient, nil); err != nil {
			return Result{Err: err}
		}
	}
	data, err := client.Data()
	if err != nil {
		return Result{Err: err}
	}
	if _, err := io.Copy(data, bytes.NewReader(message)); err != nil {
		return Result{Err: err}
	}
	if _, err := data.CloseWithResponse(); err != nil {
		var smtpErr *smtplib.SMTPError
		if errors.As(err, &smtpErr) {
			return Result{Err: err}
		}
		return Result{Ambiguous: true, Err: err}
	}
	return Result{}
}

func (s *Service) connect(ctx context.Context, channel *model.Channel) (*smtplib.Client, error) {
	address := net.JoinHostPort(channel.Host, fmt.Sprintf("%d", channel.Port))
	dialer := &net.Dialer{Timeout: 20 * time.Second}
	host := channel.Host
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = strings.Trim(host, "[]")
	}
	tlsConfig := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(20 * time.Second)
	if contextDeadline, ok := ctx.Deadline(); ok && contextDeadline.Before(deadline) {
		deadline = contextDeadline
	}
	_ = conn.SetDeadline(deadline)
	switch strings.ToLower(strings.TrimSpace(channel.Encryption)) {
	case "tls", "ssl", "implicit_tls":
		tlsConn := tls.Client(conn, tlsConfig)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return nil, err
		}
		_ = tlsConn.SetDeadline(time.Time{})
		client := smtplib.NewClient(tlsConn)
		if err := client.Hello("smtp-gateway"); err != nil {
			_ = client.Close()
			return nil, err
		}
		return client, nil
	case "starttls", "start_tls":
		client, err := smtplib.NewClientStartTLS(conn, tlsConfig)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		_ = conn.SetDeadline(time.Time{})
		return client, nil
	default:
		client := smtplib.NewClient(conn)
		if err := client.Hello("smtp-gateway"); err != nil {
			_ = client.Close()
			return nil, err
		}
		_ = conn.SetDeadline(time.Time{})
		return client, nil
	}
}

func AddressesAllowed(allowlist, address string) bool {
	allowlist = strings.TrimSpace(allowlist)
	if allowlist == "" || allowlist == "*" {
		return true
	}
	address = strings.ToLower(strings.TrimSpace(address))
	if parsed, err := mail.ParseAddress(address); err == nil {
		address = strings.ToLower(parsed.Address)
	}
	for _, item := range strings.FieldsFunc(allowlist, func(r rune) bool { return r == ',' || r == '\n' || r == ';' || r == ' ' || r == '\t' }) {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if item == "*" || item == address {
			return true
		}
		if strings.HasPrefix(item, "*@") && strings.HasSuffix(address, item[1:]) {
			return true
		}
		if strings.HasSuffix(item, "@*") && strings.HasPrefix(address, strings.TrimSuffix(item, "@*")) {
			return true
		}
	}
	return false
}

func RecipientsJSON(recipients []string) string {
	encoded, _ := json.Marshal(recipients)
	return string(encoded)
}
