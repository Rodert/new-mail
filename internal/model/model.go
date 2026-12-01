package model

import "time"

type User struct {
	ID           uint   `gorm:"primaryKey"`
	Username     string `gorm:"size:64;not null;uniqueIndex"`
	PasswordHash string `gorm:"size:255;not null"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type Channel struct {
	ID                 uint   `gorm:"primaryKey"`
	Name               string `gorm:"size:128;not null;uniqueIndex"`
	Host               string `gorm:"size:255;not null"`
	Port               uint   `gorm:"not null"`
	Encryption         string `gorm:"size:16;not null"`
	Username           string `gorm:"size:255"`
	PasswordCiphertext string `gorm:"type:text"`
	DailyLimit         uint   `gorm:"not null;default:0"`
	Weight             uint   `gorm:"not null;default:1"`
	Priority           uint   `gorm:"not null;default:100"`
	SenderAllowlist    string `gorm:"type:text"`
	Enabled            bool   `gorm:"not null;default:true"`
	Healthy            bool   `gorm:"not null;default:true"`
	LastError          string `gorm:"type:text"`
	LastCheckedAt      *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

type Credential struct {
	ID              uint   `gorm:"primaryKey"`
	Name            string `gorm:"size:128;not null"`
	Username        string `gorm:"size:128;not null;uniqueIndex"`
	PasswordHash    string `gorm:"size:255;not null"`
	SenderAllowlist string `gorm:"type:text"`
	DailyLimit      uint   `gorm:"not null;default:0"`
	Enabled         bool   `gorm:"not null;default:true"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type SendLog struct {
	ID             uint      `json:"id" gorm:"primaryKey"`
	CredentialID   uint      `json:"credential_id" gorm:"index"`
	ChannelID      uint      `json:"channel_id" gorm:"index"`
	FromAddress    string    `json:"from_address" gorm:"size:320;not null"`
	RecipientsJSON string    `json:"recipients_json" gorm:"type:text;not null"`
	Subject        string    `json:"subject" gorm:"size:998"`
	MessageSize    int64     `json:"message_size" gorm:"not null;default:0"`
	Status         string    `json:"status" gorm:"size:24;not null;index"`
	ErrorMessage   string    `json:"error_message" gorm:"type:text"`
	SentAt         time.Time `json:"sent_at" gorm:"index"`
	CreatedAt      time.Time `json:"created_at"`
}

type ChannelUsage struct {
	ID        uint      `gorm:"primaryKey"`
	ChannelID uint      `gorm:"not null;uniqueIndex:idx_channel_usage_date,priority:1"`
	UsageDate time.Time `gorm:"type:date;not null;uniqueIndex:idx_channel_usage_date,priority:2"`
	SentCount uint      `gorm:"not null;default:0"`
	UpdatedAt time.Time
}

type CredentialUsage struct {
	ID           uint      `gorm:"primaryKey"`
	CredentialID uint      `gorm:"not null;uniqueIndex:idx_credential_usage_date,priority:1"`
	UsageDate    time.Time `gorm:"type:date;not null;uniqueIndex:idx_credential_usage_date,priority:2"`
	SentCount    uint      `gorm:"not null;default:0"`
	UpdatedAt    time.Time
}

type Setting struct {
	Key       string `gorm:"primaryKey;size:128"`
	Value     string `gorm:"type:text;not null"`
	UpdatedAt time.Time
}
