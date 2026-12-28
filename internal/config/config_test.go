package config

import (
	"strings"
	"testing"
)

func setBaseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_PORT", "18001")
	t.Setenv("TZ", "Asia/Shanghai")
	t.Setenv("DB_HOST", "127.0.0.1")
	t.Setenv("DB_PORT", "5432")
	t.Setenv("DB_NAME", "testdb")
	t.Setenv("DB_USER", "tester")
	t.Setenv("DB_PASSWORD", "pass")
	t.Setenv("DB_SCHEMA", "foundation_test")
	t.Setenv("DB_SSLMODE", "disable")
	t.Setenv("LOG_DIR", t.TempDir())
	t.Setenv("UPLOAD_DIR", t.TempDir())
	for _, k := range []string{"DEEPSEEK_API_KEY", "TAVILY_API_KEY", "CLOUD_BASE_URL", "CLOUD_INTERNAL_TOKEN", "NEWS_SCHEDULE", "NEWS_LOOKBACK_HOURS", "NEWS_FOLLOW_PULL_LIMIT", "APP_ALLOWED_HOSTS"} {
		t.Setenv(k, "")
	}
}

func TestLoadValidConfig(t *testing.T) {
	setBaseEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DB.Host != "127.0.0.1" || cfg.DB.Schema != "foundation_test" || cfg.Timezone != "Asia/Shanghai" || cfg.Location == nil {
		t.Fatalf("unexpected config: %+v", cfg.DB)
	}
	if cfg.ScheduleCron != "0 7 * * *" || cfg.LookbackHours != 72 || cfg.FollowPullLimit != 50 || cfg.ModelTimeout <= 0 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.CloudEnabled() {
		t.Fatalf("cloud should be disabled without base url and token")
	}
	if !strings.HasPrefix(cfg.DSN(), "postgres://") || !strings.Contains(cfg.DSN(), "sslmode=disable") {
		t.Fatalf("unexpected DSN")
	}
}

func TestLoadRejectsInvalidSchemaAndCron(t *testing.T) {
	setBaseEnv(t)
	t.Setenv("DB_SCHEMA", "bad-schema;drop")
	t.Setenv("NEWS_SCHEDULE", "not a cron")
	_, err := Load()
	if err == nil {
		t.Fatalf("expected validation error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "DB_SCHEMA") || !strings.Contains(msg, "NEWS_SCHEDULE") {
		t.Fatalf("error did not mention both problems: %v", err)
	}
}

func TestValidateDailyCron(t *testing.T) {
	valid := []string{"0 7 * * *", "30 23 * * 1-5", "0 0 29 2 *", " 15 6 */2 * * "}
	for _, spec := range valid {
		if err := ValidateDailyCron(spec); err != nil {
			t.Fatalf("expected %q valid, got %v", spec, err)
		}
	}
	invalid := []string{
		"", "@daily", "@every 1h", "@hourly",
		"TZ=Asia/Shanghai 0 7 * * *", "CRON_TZ=UTC 0 7 * * *", "tz=UTC 0 7 * * *",
		"* 7 * * *", "*/5 * * * *", "7,19 7 * * *", "7,19 0 * * *", "1-5 7 * * *",
		"60 7 * * *", "0 24 * * *", "-1 7 * * *", "0 7 * *", "0 7 * * * *",
		"0 7 32 * *", "0 7 * 13 *",
	}
	for _, spec := range invalid {
		if err := ValidateDailyCron(spec); err == nil {
			t.Fatalf("expected %q invalid", spec)
		}
	}
}

func TestLoadAllowedHostsAndStrictCron(t *testing.T) {
	setBaseEnv(t)
	t.Setenv("APP_ALLOWED_HOSTS", " NAS.Example.com , MyNAS.local , , 192.168.1.20 ")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []string{"nas.example.com", "mynas.local", "192.168.1.20"}
	if strings.Join(cfg.AllowedHosts, "|") != strings.Join(want, "|") {
		t.Fatalf("AllowedHosts = %v, want %v", cfg.AllowedHosts, want)
	}

	t.Setenv("NEWS_SCHEDULE", "*/10 * * * *")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "NEWS_SCHEDULE") {
		t.Fatalf("expected NEWS_SCHEDULE error for */10, got %v", err)
	}
}

func TestCloudEnabledRequiresBothValues(t *testing.T) {
	cfg := Config{CloudBaseURL: "https://example.com", CloudToken: ""}
	if cfg.CloudEnabled() {
		t.Fatalf("cloud should require token")
	}
	cfg.CloudToken = "token"
	if !cfg.CloudEnabled() {
		t.Fatalf("cloud should be enabled with both values")
	}
}
