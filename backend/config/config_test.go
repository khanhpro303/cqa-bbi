package config

import (
	"os"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	// Set required env vars
	os.Setenv("JWT_SECRET", "test-jwt-secret-at-least-32-chars-long")
	os.Setenv("ENCRYPTION_KEY", "12345678901234567890123456789012")
	os.Setenv("DB_PASSWORD", "testpassword")
	defer func() {
		os.Unsetenv("JWT_SECRET")
		os.Unsetenv("ENCRYPTION_KEY")
		os.Unsetenv("DB_PASSWORD")
	}()

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.ServerPort != "8080" {
		t.Errorf("Default ServerPort should be 8080, got %s", cfg.ServerPort)
	}
	if cfg.DBName != "cqa" {
		t.Errorf("Default DBName should be cqa, got %s", cfg.DBName)
	}
	if cfg.InternalImportSecret != cfg.JWTSecret {
		t.Errorf("InternalImportSecret should default to JWTSecret")
	}
}

func TestLoadConfigMissingRequired(t *testing.T) {
	os.Unsetenv("JWT_SECRET")
	os.Unsetenv("ENCRYPTION_KEY")
	os.Unsetenv("DB_PASSWORD")

	_, err := Load()
	if err == nil {
		t.Fatal("Load should fail with missing required vars")
	}
}

func TestLoadFacebookAuthConfig(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-jwt-secret-at-least-32-chars-long")
	t.Setenv("ENCRYPTION_KEY", "12345678901234567890123456789012")
	t.Setenv("DB_PASSWORD", "testpassword")
	t.Setenv("FACEBOOK_APP_ID", "123456")
	t.Setenv("FACEBOOK_APP_SECRET", "facebook-secret")
	t.Setenv("FACEBOOK_API_VERSION", "v26.0")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.FacebookAppID != "123456" {
		t.Errorf("FacebookAppID = %q, want %q", cfg.FacebookAppID, "123456")
	}
	if cfg.FacebookAppSecret != "facebook-secret" {
		t.Errorf("FacebookAppSecret = %q, want configured secret", cfg.FacebookAppSecret)
	}
	if cfg.FacebookAPIVersion != "v26.0" {
		t.Errorf("FacebookAPIVersion = %q, want %q", cfg.FacebookAPIVersion, "v26.0")
	}
}

func TestLoadGoogleSignInConfig(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-jwt-secret-at-least-32-chars-long")
	t.Setenv("ENCRYPTION_KEY", "12345678901234567890123456789012")
	t.Setenv("DB_PASSWORD", "testpassword")
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", "id.apps.googleusercontent.com")
	t.Setenv("GOOGLE_OAUTH_CLIENT_SECRET", "google-secret")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.GoogleOAuthClientID != "id.apps.googleusercontent.com" || cfg.GoogleOAuthClientSecret != "google-secret" {
		t.Errorf("Google sign-in = %q, %q", cfg.GoogleOAuthClientID, cfg.GoogleOAuthClientSecret)
	}
}

func TestLoadABZExportConfig(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-jwt-secret-at-least-32-chars-long")
	t.Setenv("ENCRYPTION_KEY", "12345678901234567890123456789012")
	t.Setenv("DB_PASSWORD", "testpassword")
	t.Setenv("CQA_ABZ_EXPORT_SECRET", "dedicated-abz-secret")
	t.Setenv("CQA_ABZ_EXPORT_TENANT_ID", "tenant-a")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.ABZExportSecret != "dedicated-abz-secret" || cfg.ABZExportTenantID != "tenant-a" {
		t.Fatalf("unexpected ABZ export config: secret=%q tenant=%q", cfg.ABZExportSecret, cfg.ABZExportTenantID)
	}
}

func TestDSN(t *testing.T) {
	cfg := &Config{
		DBUser:     "testuser",
		DBPassword: "testpass",
		DBHost:     "localhost",
		DBPort:     "3306",
		DBName:     "testdb",
	}
	dsn := cfg.DSN()
	expected := "testuser:testpass@tcp(localhost:3306)/testdb?charset=utf8mb4&parseTime=True&loc=Local"
	if dsn != expected {
		t.Errorf("DSN = %q, want %q", dsn, expected)
	}
}

func TestIsProduction(t *testing.T) {
	cfg := &Config{Env: "production"}
	if !cfg.IsProduction() {
		t.Error("Should be production")
	}

	cfg.Env = "development"
	if cfg.IsProduction() {
		t.Error("Should not be production")
	}
}

// The sales warehouse URL carries a password: it must come from the
// environment alone, never from a default in the code.
func TestLoadPostgresURLHasNoDefault(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-jwt-secret-at-least-32-chars-long")
	t.Setenv("ENCRYPTION_KEY", "12345678901234567890123456789012")
	t.Setenv("DB_PASSWORD", "testpassword")
	t.Setenv("POSTGRES_URL", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.PostgresURL != "" {
		t.Error("PostgresURL must be empty when POSTGRES_URL is not set")
	}

	const want = "postgresql://reader:example@db.test:5432/sales"
	t.Setenv("POSTGRES_URL", want)
	if cfg, err = Load(); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.PostgresURL != want {
		t.Errorf("PostgresURL = %q, want %q", cfg.PostgresURL, want)
	}
}
