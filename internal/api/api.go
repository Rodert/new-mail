package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rodert/new-mail/internal/config"
	"github.com/rodert/new-mail/internal/model"
	"github.com/rodert/new-mail/internal/relay"
	"github.com/rodert/new-mail/internal/security"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var errAdminConfigured = errors.New("administrator is already configured")

type API struct {
	db       *gorm.DB
	relay    *relay.Service
	cipher   *security.Cipher
	config   config.Config
	sessions *security.SessionSigner
}

func NewRouter(db *gorm.DB, relayService *relay.Service, cipher *security.Cipher, cfg config.Config) *gin.Engine {
	api := &API{db: db, relay: relayService, cipher: cipher, config: cfg, sessions: security.NewSessionSigner(cfg.AppSecret)}
	router := gin.New()
	router.Use(gin.Recovery())
	router.GET("/healthz", api.health)
	router.GET("/api/auth/status", api.authStatus)
	router.POST("/api/setup", api.setup)
	router.POST("/api/auth/login", api.login)

	protected := router.Group("/api")
	protected.Use(api.requireAuth)
	protected.POST("/auth/logout", api.logout)
	protected.GET("/me", api.me)
	protected.GET("/dashboard", api.dashboard)
	protected.GET("/channels", api.listChannels)
	protected.POST("/channels", api.createChannel)
	protected.PUT("/channels/:id", api.updateChannel)
	protected.DELETE("/channels/:id", api.deleteChannel)
	protected.POST("/channels/:id/test", api.testChannel)
	protected.GET("/credentials", api.listCredentials)
	protected.POST("/credentials", api.createCredential)
	protected.PUT("/credentials/:id", api.updateCredential)
	protected.DELETE("/credentials/:id", api.deleteCredential)
	protected.GET("/logs", api.logs)
	protected.GET("/settings", api.getSettings)
	protected.PUT("/settings", api.updateSettings)
	return router
}

func (a *API) health(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	sqlDB, err := a.db.DB()
	if err != nil || sqlDB.PingContext(ctx) != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "version": a.config.ApplicationVersion})
}

func (a *API) authStatus(c *gin.Context) {
	var count int64
	if err := a.db.Model(&model.User{}).Count(&count).Error; err != nil {
		respondError(c, http.StatusInternalServerError, err)
		return
	}
	response := gin.H{"setup_required": count == 0, "authenticated": false}
	if userID, ok := a.sessionUser(c); ok {
		var user model.User
		if err := a.db.First(&user, userID).Error; err == nil {
			response["authenticated"] = true
			response["user"] = gin.H{"id": user.ID, "username": user.Username}
		}
	}
	c.JSON(http.StatusOK, response)
}

type setupRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

func (a *API) setup(c *gin.Context) {
	var request setupRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		respondError(c, http.StatusBadRequest, errors.New("username and password are required"))
		return
	}
	username := strings.TrimSpace(request.Username)
	if len(username) < 3 || len(username) > 64 {
		respondError(c, http.StatusBadRequest, errors.New("username must contain 3 to 64 characters"))
		return
	}
	hash, err := security.HashPassword(request.Password)
	if err != nil {
		respondError(c, http.StatusBadRequest, err)
		return
	}
	user := model.User{Username: username, PasswordHash: hash}
	err = a.db.Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&model.User{}).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return errAdminConfigured
		}
		marker := model.Setting{Key: "_admin_setup_lock", Value: "1"}
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&marker)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errAdminConfigured
		}
		return tx.Create(&user).Error
	})
	if err != nil {
		if errors.Is(err, errAdminConfigured) {
			respondError(c, http.StatusConflict, err)
			return
		}
		respondError(c, http.StatusInternalServerError, err)
		return
	}
	a.setSession(c, user.ID)
	c.JSON(http.StatusCreated, gin.H{"user": gin.H{"id": user.ID, "username": user.Username}})
}

type loginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

func (a *API) login(c *gin.Context) {
	var request loginRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		respondError(c, http.StatusBadRequest, errors.New("username and password are required"))
		return
	}
	var user model.User
	if err := a.db.Where("username = ?", strings.TrimSpace(request.Username)).First(&user).Error; err != nil || !security.CheckPassword(user.PasswordHash, request.Password) {
		respondError(c, http.StatusUnauthorized, errors.New("invalid username or password"))
		return
	}
	a.setSession(c, user.ID)
	c.JSON(http.StatusOK, gin.H{"user": gin.H{"id": user.ID, "username": user.Username}})
}

func (a *API) logout(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{Name: a.config.CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.config.CookieSecure, SameSite: http.SameSiteLaxMode})
	c.Status(http.StatusNoContent)
}

func (a *API) me(c *gin.Context) {
	userID, _ := a.sessionUser(c)
	var user model.User
	if err := a.db.First(&user, userID).Error; err != nil {
		respondError(c, http.StatusNotFound, errors.New("administrator not found"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": user.ID, "username": user.Username})
}

func (a *API) requireAuth(c *gin.Context) {
	userID, ok := a.sessionUser(c)
	if !ok {
		respondError(c, http.StatusUnauthorized, errors.New("authentication required"))
		c.Abort()
		return
	}
	var user model.User
	if err := a.db.Select("id").First(&user, userID).Error; err != nil {
		respondError(c, http.StatusUnauthorized, errors.New("authentication required"))
		c.Abort()
		return
	}
	c.Set("user_id", userID)
	c.Next()
}

func (a *API) sessionUser(c *gin.Context) (uint, bool) {
	token := ""
	if cookie, err := c.Cookie(a.config.CookieName); err == nil {
		token = cookie
	}
	if token == "" {
		authorization := strings.TrimSpace(c.GetHeader("Authorization"))
		if strings.HasPrefix(strings.ToLower(authorization), "bearer ") {
			token = strings.TrimSpace(authorization[7:])
		}
	}
	if token == "" {
		return 0, false
	}
	return a.sessions.Verify(token, time.Now())
}

func (a *API) setSession(c *gin.Context, userID uint) {
	token := a.sessions.Sign(userID, time.Now().Add(7*24*time.Hour))
	http.SetCookie(c.Writer, &http.Cookie{Name: a.config.CookieName, Value: token, Path: "/", MaxAge: 7 * 24 * 3600, HttpOnly: true, Secure: a.config.CookieSecure, SameSite: http.SameSiteLaxMode})
}

type channelRequest struct {
	Name            string `json:"name" binding:"required"`
	Host            string `json:"host" binding:"required"`
	Port            uint   `json:"port" binding:"required"`
	Encryption      string `json:"encryption"`
	Username        string `json:"username"`
	Password        string `json:"password"`
	DailyLimit      uint   `json:"daily_limit"`
	Weight          uint   `json:"weight"`
	Priority        uint   `json:"priority"`
	SenderAllowlist string `json:"sender_allowlist"`
	Enabled         *bool  `json:"enabled"`
}

type channelResponse struct {
	ID                 uint       `json:"id"`
	Name               string     `json:"name"`
	Host               string     `json:"host"`
	Port               uint       `json:"port"`
	Encryption         string     `json:"encryption"`
	Username           string     `json:"username"`
	DailyLimit         uint       `json:"daily_limit"`
	Weight             uint       `json:"weight"`
	Priority           uint       `json:"priority"`
	SenderAllowlist    string     `json:"sender_allowlist"`
	Enabled            bool       `json:"enabled"`
	Healthy            bool       `json:"healthy"`
	LastError          string     `json:"last_error"`
	LastCheckedAt      *time.Time `json:"last_checked_at"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
	PasswordConfigured bool       `json:"password_configured"`
	TodaySent          uint       `json:"today_sent"`
	TodayLimit         uint       `json:"today_limit"`
	Status             string     `json:"status"`
}

func (a *API) listChannels(c *gin.Context) {
	var channels []model.Channel
	if err := a.db.Order("priority asc").Order("id asc").Find(&channels).Error; err != nil {
		respondError(c, http.StatusInternalServerError, err)
		return
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	responses := make([]channelResponse, 0, len(channels))
	for _, channel := range channels {
		var usage model.ChannelUsage
		_ = a.db.Where("channel_id = ? AND usage_date = ?", channel.ID, today).First(&usage).Error
		status := "healthy"
		if !channel.Enabled {
			status = "disabled"
		} else if !channel.Healthy {
			status = "unhealthy"
		}
		responses = append(responses, channelView(channel, usage.SentCount, status))
	}
	c.JSON(http.StatusOK, responses)
}

func (a *API) createChannel(c *gin.Context) {
	var request channelRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		respondError(c, http.StatusBadRequest, errors.New("invalid channel payload"))
		return
	}
	channel, err := a.channelFromRequest(request, nil)
	if err != nil {
		respondError(c, http.StatusBadRequest, err)
		return
	}
	if err := a.db.Create(&channel).Error; err != nil {
		respondError(c, http.StatusBadRequest, err)
		return
	}
	c.JSON(http.StatusCreated, channelView(channel, 0, "healthy"))
}

func (a *API) updateChannel(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var existing model.Channel
	if err := a.db.First(&existing, id).Error; err != nil {
		respondError(c, http.StatusNotFound, errors.New("channel not found"))
		return
	}
	var request channelRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		respondError(c, http.StatusBadRequest, errors.New("invalid channel payload"))
		return
	}
	updated, err := a.channelFromRequest(request, &existing)
	if err != nil {
		respondError(c, http.StatusBadRequest, err)
		return
	}
	if err := a.db.Save(&updated).Error; err != nil {
		respondError(c, http.StatusBadRequest, err)
		return
	}
	c.JSON(http.StatusOK, channelView(updated, 0, channelStatus(updated)))
}

func (a *API) deleteChannel(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := a.db.Delete(&model.Channel{}, id).Error; err != nil {
		respondError(c, http.StatusInternalServerError, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (a *API) testChannel(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var channel model.Channel
	if err := a.db.First(&channel, id).Error; err != nil {
		respondError(c, http.StatusNotFound, errors.New("channel not found"))
		return
	}
	if err := a.relay.Test(c.Request.Context(), &channel); err != nil {
		respondError(c, http.StatusBadGateway, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "message": "connection and authentication succeeded"})
}

func (a *API) channelFromRequest(request channelRequest, existing *model.Channel) (model.Channel, error) {
	encryption := strings.ToLower(strings.TrimSpace(request.Encryption))
	if encryption == "" {
		encryption = "starttls"
	}
	if encryption != "plain" && encryption != "starttls" && encryption != "tls" {
		return model.Channel{}, errors.New("encryption must be plain, starttls, or tls")
	}
	if request.Port == 0 || request.Port > 65535 {
		return model.Channel{}, errors.New("port must be between 1 and 65535")
	}
	channel := model.Channel{Name: strings.TrimSpace(request.Name), Host: strings.TrimSpace(request.Host), Port: request.Port, Encryption: encryption, Username: strings.TrimSpace(request.Username), DailyLimit: request.DailyLimit, Weight: request.Weight, Priority: request.Priority, SenderAllowlist: strings.TrimSpace(request.SenderAllowlist), Enabled: true, Healthy: true}
	if channel.Name == "" || channel.Host == "" {
		return model.Channel{}, errors.New("name and host are required")
	}
	if channel.Weight == 0 {
		channel.Weight = 1
	}
	if channel.Priority == 0 {
		channel.Priority = 100
	}
	if existing != nil {
		channel.ID = existing.ID
		channel.CreatedAt = existing.CreatedAt
		channel.Healthy = existing.Healthy
		channel.LastError = existing.LastError
		channel.LastCheckedAt = existing.LastCheckedAt
		channel.PasswordCiphertext = existing.PasswordCiphertext
		channel.Enabled = existing.Enabled
		if request.Enabled != nil {
			channel.Enabled = *request.Enabled
		}
	} else if request.Enabled != nil {
		channel.Enabled = *request.Enabled
	}
	if request.Password != "" {
		password, err := a.cipher.Encrypt(request.Password)
		if err != nil {
			return model.Channel{}, err
		}
		channel.PasswordCiphertext = password
	}
	return channel, nil
}

type credentialRequest struct {
	Name            string `json:"name" binding:"required"`
	Username        string `json:"username" binding:"required"`
	Password        string `json:"password"`
	SenderAllowlist string `json:"sender_allowlist"`
	DailyLimit      uint   `json:"daily_limit"`
	Enabled         *bool  `json:"enabled"`
}

type credentialResponse struct {
	ID              uint      `json:"id"`
	Name            string    `json:"name"`
	Username        string    `json:"username"`
	SenderAllowlist string    `json:"sender_allowlist"`
	DailyLimit      uint      `json:"daily_limit"`
	Enabled         bool      `json:"enabled"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (a *API) listCredentials(c *gin.Context) {
	var credentials []model.Credential
	if err := a.db.Order("id desc").Find(&credentials).Error; err != nil {
		respondError(c, http.StatusInternalServerError, err)
		return
	}
	responses := make([]credentialResponse, 0, len(credentials))
	for _, credential := range credentials {
		responses = append(responses, credentialResponse{ID: credential.ID, Name: credential.Name, Username: credential.Username, SenderAllowlist: credential.SenderAllowlist, DailyLimit: credential.DailyLimit, Enabled: credential.Enabled, CreatedAt: credential.CreatedAt, UpdatedAt: credential.UpdatedAt})
	}
	c.JSON(http.StatusOK, responses)
}

func (a *API) createCredential(c *gin.Context) {
	var request credentialRequest
	if err := c.ShouldBindJSON(&request); err != nil || request.Password == "" {
		respondError(c, http.StatusBadRequest, errors.New("name, username, and password are required"))
		return
	}
	passwordHash, err := security.HashPassword(request.Password)
	if err != nil {
		respondError(c, http.StatusBadRequest, err)
		return
	}
	enabled := true
	if request.Enabled != nil {
		enabled = *request.Enabled
	}
	credential := model.Credential{Name: strings.TrimSpace(request.Name), Username: strings.TrimSpace(request.Username), PasswordHash: passwordHash, SenderAllowlist: strings.TrimSpace(request.SenderAllowlist), DailyLimit: request.DailyLimit, Enabled: enabled}
	if credential.Name == "" || credential.Username == "" {
		respondError(c, http.StatusBadRequest, errors.New("name and username are required"))
		return
	}
	if err := a.db.Create(&credential).Error; err != nil {
		respondError(c, http.StatusBadRequest, err)
		return
	}
	c.JSON(http.StatusCreated, credentialView(credential))
}

func (a *API) updateCredential(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var credential model.Credential
	if err := a.db.First(&credential, id).Error; err != nil {
		respondError(c, http.StatusNotFound, errors.New("credential not found"))
		return
	}
	var request credentialRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		respondError(c, http.StatusBadRequest, errors.New("invalid credential payload"))
		return
	}
	if strings.TrimSpace(request.Name) != "" {
		credential.Name = strings.TrimSpace(request.Name)
	}
	if strings.TrimSpace(request.Username) != "" {
		credential.Username = strings.TrimSpace(request.Username)
	}
	credential.SenderAllowlist = strings.TrimSpace(request.SenderAllowlist)
	credential.DailyLimit = request.DailyLimit
	if request.Enabled != nil {
		credential.Enabled = *request.Enabled
	}
	if request.Password != "" {
		hash, err := security.HashPassword(request.Password)
		if err != nil {
			respondError(c, http.StatusBadRequest, err)
			return
		}
		credential.PasswordHash = hash
	}
	if err := a.db.Save(&credential).Error; err != nil {
		respondError(c, http.StatusBadRequest, err)
		return
	}
	c.JSON(http.StatusOK, credentialView(credential))
}

func (a *API) deleteCredential(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := a.db.Delete(&model.Credential{}, id).Error; err != nil {
		respondError(c, http.StatusInternalServerError, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func credentialView(credential model.Credential) credentialResponse {
	return credentialResponse{ID: credential.ID, Name: credential.Name, Username: credential.Username, SenderAllowlist: credential.SenderAllowlist, DailyLimit: credential.DailyLimit, Enabled: credential.Enabled, CreatedAt: credential.CreatedAt, UpdatedAt: credential.UpdatedAt}
}

func (a *API) logs(c *gin.Context) {
	page := queryInt(c, "page", 1)
	pageSize := queryInt(c, "page_size", 20)
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	var total int64
	a.db.Model(&model.SendLog{}).Count(&total)
	var logs []model.SendLog
	if err := a.db.Order("id desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&logs).Error; err != nil {
		respondError(c, http.StatusInternalServerError, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": logs, "page": page, "page_size": pageSize, "total": total})
}

func (a *API) dashboard(c *gin.Context) {
	now := time.Now().UTC()
	startToday := now.Truncate(24 * time.Hour)
	var todayTotal, todaySent, allSent int64
	a.db.Model(&model.SendLog{}).Where("created_at >= ?", startToday).Count(&todayTotal)
	a.db.Model(&model.SendLog{}).Where("created_at >= ? AND status = ?", startToday, "sent").Count(&todaySent)
	a.db.Model(&model.SendLog{}).Where("status = ?", "sent").Count(&allSent)
	var channels, healthy int64
	a.db.Model(&model.Channel{}).Where("enabled = ?", true).Count(&channels)
	a.db.Model(&model.Channel{}).Where("enabled = ? AND healthy = ?", true, true).Count(&healthy)
	var lastWeek []model.SendLog
	a.db.Where("created_at >= ?", startToday.AddDate(0, 0, -6)).Find(&lastWeek)
	var recentLogs []model.SendLog
	if err := a.db.Order("id desc").Limit(6).Find(&recentLogs).Error; err != nil {
		respondError(c, http.StatusInternalServerError, err)
		return
	}
	totals := make(map[string]int64)
	sent := make(map[string]int64)
	for index := 0; index < 7; index++ {
		day := startToday.AddDate(0, 0, -6+index)
		totals[day.Format("2006-01-02")] = 0
		sent[day.Format("2006-01-02")] = 0
	}
	for _, entry := range lastWeek {
		key := entry.CreatedAt.UTC().Format("2006-01-02")
		totals[key]++
		if entry.Status == "sent" {
			sent[key]++
		}
	}
	trend := make([]gin.H, 0, 7)
	for index := 0; index < 7; index++ {
		key := startToday.AddDate(0, 0, -6+index).Format("2006-01-02")
		trend = append(trend, gin.H{"date": key, "total": totals[key], "sent": sent[key]})
	}
	rate := float64(0)
	if todayTotal > 0 {
		rate = float64(todaySent) / float64(todayTotal) * 100
	}
	c.JSON(http.StatusOK, gin.H{"today_total": todayTotal, "today_sent": todaySent, "today_success_rate": rate, "all_sent": allSent, "channels_enabled": channels, "channels_healthy": healthy, "trend": trend, "recent_logs": recentLogs})
}

func (a *API) getSettings(c *gin.Context) {
	var settings []model.Setting
	if err := a.db.Find(&settings).Error; err != nil {
		respondError(c, http.StatusInternalServerError, err)
		return
	}
	values := map[string]string{
		"smtp_domain":         a.config.SMTPDomain,
		"smtp_addr":           a.config.SMTPAddr,
		"smtp_starttls_addr":  a.config.SMTPStartTLSAddr,
		"smtp_tls_addr":       a.config.SMTPTLSAddr,
		"max_message_bytes":   strconv.FormatInt(a.config.MaxMessageBytes, 10),
		"max_recipients":      strconv.Itoa(a.config.MaxRecipients),
		"allow_insecure_auth": strconv.FormatBool(a.config.AllowInsecureAuth),
		"tls_configured":      strconv.FormatBool(a.config.TLSCertFile != "" && a.config.TLSKeyFile != ""),
		"routing_strategy":    "weighted",
		"application_version": a.config.ApplicationVersion,
	}
	for _, setting := range settings {
		if setting.Key == "routing_strategy" {
			values[setting.Key] = setting.Value
		}
	}
	c.JSON(http.StatusOK, values)
}

func (a *API) updateSettings(c *gin.Context) {
	var values map[string]string
	if err := c.ShouldBindJSON(&values); err != nil {
		respondError(c, http.StatusBadRequest, errors.New("settings must be a JSON object"))
		return
	}
	strategy := strings.TrimSpace(values["routing_strategy"])
	if strategy != "weighted" && strategy != "round_robin" {
		respondError(c, http.StatusBadRequest, errors.New("routing_strategy must be weighted or round_robin"))
		return
	}
	setting := model.Setting{Key: "routing_strategy", Value: strategy}
	if err := a.db.Save(&setting).Error; err != nil {
		respondError(c, http.StatusInternalServerError, err)
		return
	}
	a.getSettings(c)
}

func pathID(c *gin.Context) (uint, bool) {
	parsed, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || parsed == 0 {
		respondError(c, http.StatusBadRequest, errors.New("invalid id"))
		return 0, false
	}
	return uint(parsed), true
}

func queryInt(c *gin.Context, key string, fallback int) int {
	parsed, err := strconv.Atoi(c.Query(key))
	if err != nil {
		return fallback
	}
	return parsed
}

func channelStatus(channel model.Channel) string {
	if !channel.Enabled {
		return "disabled"
	}
	if !channel.Healthy {
		return "unhealthy"
	}
	return "healthy"
}

func channelView(channel model.Channel, todaySent uint, status string) channelResponse {
	return channelResponse{
		ID: channel.ID, Name: channel.Name, Host: channel.Host, Port: channel.Port,
		Encryption: channel.Encryption, Username: channel.Username, DailyLimit: channel.DailyLimit,
		Weight: channel.Weight, Priority: channel.Priority, SenderAllowlist: channel.SenderAllowlist,
		Enabled: channel.Enabled, Healthy: channel.Healthy, LastError: channel.LastError,
		LastCheckedAt: channel.LastCheckedAt, CreatedAt: channel.CreatedAt, UpdatedAt: channel.UpdatedAt,
		PasswordConfigured: channel.PasswordCiphertext != "", TodaySent: todaySent,
		TodayLimit: channel.DailyLimit, Status: status,
	}
}

func respondError(c *gin.Context, status int, err error) {
	message := "request failed"
	if err != nil {
		message = err.Error()
	}
	c.JSON(status, gin.H{"error": message})
}
