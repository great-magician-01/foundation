package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/robfig/cron/v3"
)

type DBConfig struct {
	Host     string
	Port     int
	Name     string
	User     string
	Password string
	Schema   string
	SSLMode  string
}

type Config struct {
	AppPort            string
	AllowedHosts       []string
	Timezone           string
	Location           *time.Location
	LogDir             string
	UploadDir          string
	DB                 DBConfig
	DeepSeekAPIKey     string
	DeepSeekBaseURL    string
	DeepSeekModel      string
	TavilyAPIKey       string
	TavilyBaseURL      string
	CloudBaseURL       string
	CloudToken         string
	ScheduleCron       string
	LookbackHours      int
	FollowPullLimit    int
	RunTimeout         time.Duration
	ProviderTimeout    time.Duration
	ModelTimeout       time.Duration
	OutboxPollEvery    time.Duration
	SchedulerPollEvery time.Duration
	CatchUpMaxDays     int
	LogLevel           string
}

func Load() (Config, error) {
	_ = godotenv.Load(".env")

	cfg := Config{
		AppPort:         envOrDefault("APP_PORT", "16893"),
		Timezone:        envOrDefault("TZ", "Asia/Shanghai"),
		LogDir:          envOrDefault("LOG_DIR", "data/logs"),
		UploadDir:       envOrDefault("UPLOAD_DIR", "data/uploads"),
		DeepSeekAPIKey:  strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY")),
		DeepSeekBaseURL: strings.TrimRight(envOrDefault("DEEPSEEK_BASE_URL", "https://api.deepseek.com"), "/"),
		DeepSeekModel:   envOrDefault("DEEPSEEK_MODEL", "deepseek-chat"),
		TavilyAPIKey:    strings.TrimSpace(os.Getenv("TAVILY_API_KEY")),
		TavilyBaseURL:   strings.TrimRight(envOrDefault("TAVILY_BASE_URL", "https://api.tavily.com"), "/"),
		CloudBaseURL:    strings.TrimRight(strings.TrimSpace(os.Getenv("CLOUD_BASE_URL")), "/"),
		CloudToken:      strings.TrimSpace(os.Getenv("CLOUD_INTERNAL_TOKEN")),
		ScheduleCron:    envOrDefault("NEWS_SCHEDULE", "0 7 * * *"),
		LogLevel:        envOrDefault("LOG_LEVEL", "info"),
	}
	for _, h := range strings.Split(os.Getenv("APP_ALLOWED_HOSTS"), ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			cfg.AllowedHosts = append(cfg.AllowedHosts, h)
		}
	}

	dbPort, err := strconv.Atoi(envOrDefault("DB_PORT", "5432"))
	if err != nil || dbPort < 1 || dbPort > 65535 {
		return cfg, fmt.Errorf("DB_PORT must be a valid port")
	}
	cfg.DB = DBConfig{
		Host:     strings.TrimSpace(os.Getenv("DB_HOST")),
		Port:     dbPort,
		Name:     strings.TrimSpace(os.Getenv("DB_NAME")),
		User:     strings.TrimSpace(os.Getenv("DB_USER")),
		Password: os.Getenv("DB_PASSWORD"),
		Schema:   envOrDefault("DB_SCHEMA", "public"),
		SSLMode:  envOrDefault("DB_SSLMODE", "disable"),
	}

	var problems []string
	if cfg.DB.Host == "" {
		problems = append(problems, "DB_HOST is required")
	}
	if cfg.DB.Name == "" {
		problems = append(problems, "DB_NAME is required")
	}
	if cfg.DB.User == "" {
		problems = append(problems, "DB_USER is required")
	}
	if !validIdentifier(cfg.DB.Schema) {
		problems = append(problems, "DB_SCHEMA must be a safe PostgreSQL identifier")
	}
	if err := validateCron(cfg.ScheduleCron); err != nil {
		problems = append(problems, "NEWS_SCHEDULE "+err.Error())
	}
	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		problems = append(problems, "TZ is not a valid timezone")
	} else {
		cfg.Location = loc
	}
	if port, err := strconv.Atoi(cfg.AppPort); err != nil || port < 1 || port > 65535 {
		problems = append(problems, "APP_PORT must be a valid port")
	}

	cfg.LookbackHours = envInt("NEWS_LOOKBACK_HOURS", 72, 1, 720, &problems)
	cfg.FollowPullLimit = envInt("NEWS_FOLLOW_PULL_LIMIT", 50, 1, 200, &problems)
	cfg.CatchUpMaxDays = envInt("NEWS_CATCHUP_MAX_DAYS", 2, 0, 30, &problems)
	cfg.RunTimeout = envDuration("NEWS_RUN_TIMEOUT", 25*time.Minute, &problems)
	cfg.ProviderTimeout = envDuration("PROVIDER_TIMEOUT", 90*time.Second, &problems)
	cfg.ModelTimeout = envDuration("MODEL_TIMEOUT", 180*time.Second, &problems)
	cfg.OutboxPollEvery = envDuration("OUTBOX_POLL_INTERVAL", 5*time.Second, &problems)
	cfg.SchedulerPollEvery = envDuration("SCHEDULER_POLL_INTERVAL", 20*time.Second, &problems)
	if cfg.OutboxPollEvery < 500*time.Millisecond || cfg.SchedulerPollEvery < time.Second {
		problems = append(problems, "poll intervals must be at least 500ms and 1s")
	}
	if len(problems) > 0 {
		return cfg, fmt.Errorf("invalid configuration: %s", strings.Join(problems, "; "))
	}
	return cfg, nil
}

func (c Config) CloudEnabled() bool {
	return c.CloudBaseURL != "" && c.CloudToken != ""
}

func (c Config) DSN() string {
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.DB.User, c.DB.Password),
		Host:   net.JoinHostPort(c.DB.Host, strconv.Itoa(c.DB.Port)),
		Path:   c.DB.Name,
	}
	q := u.Query()
	if c.DB.SSLMode != "" {
		q.Set("sslmode", c.DB.SSLMode)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// ValidateDailyCron validates a 5-field cron expression with fixed minute and hour
// so a daily schedule can fire at most once per day.
func ValidateDailyCron(spec string) error {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return errors.New("cron 表达式不能为空")
	}
	upper := strings.ToUpper(spec)
	if strings.HasPrefix(upper, "TZ=") || strings.HasPrefix(upper, "CRON_TZ=") {
		return errors.New("不支持 TZ= 或 CRON_TZ= 前缀，请通过 TZ 环境变量设置时区")
	}
	fields := strings.Fields(spec)
	if len(fields) != 5 {
		return errors.New("必须是 5 段 cron 表达式（分 时 日 月 周），不支持 @daily、@every 等描述符")
	}
	if !isFixedDigitsInRange(fields[0], 0, 59) {
		return errors.New("分钟字段必须是 0-59 的固定数字，不支持 *、步长或列表")
	}
	if !isFixedDigitsInRange(fields[1], 0, 23) {
		return errors.New("小时字段必须是 0-23 的固定数字，不支持 *、步长或列表")
	}
	if _, err := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow).Parse(spec); err != nil {
		return fmt.Errorf("不是有效的 cron 表达式：%v", err)
	}
	return nil
}

func isFixedDigitsInRange(field string, min, max int) bool {
	if field == "" {
		return false
	}
	for i := 0; i < len(field); i++ {
		if field[i] < '0' || field[i] > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(field)
	return err == nil && n >= min && n <= max
}

func validateCron(spec string) error {
	return ValidateDailyCron(spec)
}

func validIdentifier(value string) bool {
	if value == "" || len(value) > 63 {
		return false
	}
	for i, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback, min, max int, problems *[]string) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < min || v > max {
		*problems = append(*problems, fmt.Sprintf("%s must be between %d and %d", key, min, max))
		return fallback
	}
	return v
}

func envDuration(key string, fallback time.Duration, problems *[]string) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := time.ParseDuration(raw)
	if err != nil || v <= 0 {
		*problems = append(*problems, key+" must be a positive duration")
		return fallback
	}
	return v
}
