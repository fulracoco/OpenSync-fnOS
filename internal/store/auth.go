package store

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	standaloneAuthKey = "standalone_auth"

	argonTime    uint32 = 3
	argonMemory  uint32 = 64 * 1024
	argonThreads uint8  = 1
	argonKeyLen  uint32 = 32
	argonSaltLen        = 16
)

// StandaloneAuthConfig stores the administrator credentials for standalone/Docker deployments.
type StandaloneAuthConfig struct {
	Username     string `json:"username"`
	PasswordHash string `json:"password_hash"`
	SessionEpoch int64  `json:"session_epoch"`
	UpdatedAt    int64  `json:"updated_at"`
}

// Configured reports whether a standalone administrator password has been initialized.
func (c StandaloneAuthConfig) Configured() bool {
	return strings.TrimSpace(c.Username) != "" && strings.TrimSpace(c.PasswordHash) != ""
}

// HashStandalonePassword hashes password with Argon2id using a random 16-byte salt.
func HashStandalonePassword(password string) (string, error) {
	if password == "" {
		return "", errors.New("password cannot be empty")
	}
	salt := make([]byte, argonSaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	defer clear(hash)
	return fmt.Sprintf(
		"argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemory,
		argonTime,
		argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

// VerifyStandalonePassword validates password against an Argon2id hash encoded by HashStandalonePassword.
func VerifyStandalonePassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "argon2id" {
		return false
	}
	var version int
	if _, err := fmt.Sscanf(parts[1], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}
	var memory, iterations uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[2], "m=%d,t=%d,p=%d", &memory, &iterations, &threads); err != nil {
		return false
	}
	if memory == 0 || iterations == 0 || threads == 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(salt) == 0 {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(expected) == 0 {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, iterations, memory, threads, uint32(len(expected)))
	defer clear(actual)
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

// GetStandaloneAuth loads the standalone administrator credential record.
func (s *Store) GetStandaloneAuth(ctx context.Context) (StandaloneAuthConfig, error) {
	var cfg StandaloneAuthConfig
	var raw string
	err := s.readDB.QueryRowContext(ctx, "SELECT value_json FROM app_settings WHERE key = ?;", standaloneAuthKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("query standalone auth: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return cfg, fmt.Errorf("decode standalone auth: %w", err)
	}
	return cfg, nil
}

// SaveStandaloneAuth persists the standalone administrator credential record.
func (s *Store) SaveStandaloneAuth(ctx context.Context, cfg StandaloneAuthConfig) error {
	cfg.Username = strings.TrimSpace(cfg.Username)
	if cfg.Username == "" {
		cfg.Username = "admin"
	}
	if cfg.SessionEpoch <= 0 {
		cfg.SessionEpoch = 1
	}
	now := time.Now().Unix()
	cfg.UpdatedAt = now
	raw, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("encode standalone auth: %w", err)
	}
	_, err = s.writeDB.ExecContext(ctx, `
		INSERT INTO app_settings(key, value_json, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at;
	`, standaloneAuthKey, string(raw), now)
	if err != nil {
		return fmt.Errorf("save standalone auth: %w", err)
	}
	return nil
}

// BootstrapStandaloneAuth ensures standalone credentials match the provided
// environment username/password when password is non-empty.
func (s *Store) BootstrapStandaloneAuth(ctx context.Context, username, password string) error {
	password = strings.TrimSpace(password)
	if password == "" {
		return nil
	}
	username = strings.TrimSpace(username)
	if username == "" {
		username = "admin"
	}
	current, err := s.GetStandaloneAuth(ctx)
	if err != nil {
		return err
	}
	if current.Configured() && current.Username == username && VerifyStandalonePassword(password, current.PasswordHash) {
		return nil
	}
	hash, err := HashStandalonePassword(password)
	if err != nil {
		return err
	}
	nextEpoch := current.SessionEpoch + 1
	if nextEpoch <= 0 {
		nextEpoch = 1
	}
	return s.SaveStandaloneAuth(ctx, StandaloneAuthConfig{
		Username:     username,
		PasswordHash: hash,
		SessionEpoch: nextEpoch,
	})
}
