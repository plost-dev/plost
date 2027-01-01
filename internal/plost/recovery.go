package plost

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func openExistingForRecovery(cfg Config) (*sql.DB, func(), error) {
	dir, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return nil, nil, err
	}
	cfg.DataDir = dir
	if err := DatabaseEnv(&cfg); err != nil {
		return nil, nil, err
	}
	switch cfg.DatabaseEngine {
	case "sqlite":
		if _, err := os.Stat(filepath.Join(dir, "plost.db")); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil, errors.New("未找到现有 SQLite 数据库，请核对 -data 目录")
			}
			return nil, nil, err
		}
	case "opendb":
		if _, err := os.Stat(filepath.Join(dir, "plost.odb")); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil, errors.New("未找到现有 OpenDB 数据库，请核对 -data 目录")
			}
			return nil, nil, err
		}
	case "postgres":
		if cfg.DatabaseURL == "" {
			return nil, nil, errors.New("请先通过 PLOST_DATABASE_URL 或 -env-file 配置 PostgreSQL 连接地址")
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, nil, err
	}
	lock, err := lockDirectory(dir)
	if err != nil {
		return nil, nil, err
	}
	db, rdb, err := openStorage(cfg)
	if err != nil {
		unlockDirectory(lock)
		return nil, nil, err
	}
	cleanup := func() {
		if rdb != nil {
			_ = rdb.Close()
		}
		_ = db.Close()
		unlockDirectory(lock)
	}
	return db, cleanup, nil
}

// ResetAdminPassword updates the singleton administrator's password offline,
// invalidates all active sessions, and records a privacy-safe CLI audit event.
func ResetAdminPassword(cfg Config, newPassword string) (string, error) {
	if !validPassword(newPassword) {
		return "", errors.New("密码至少需要 8 个字符，最长 72 字节")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	db, cleanup, err := openExistingForRecovery(cfg)
	if err != nil {
		return "", err
	}
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var email string
	if err := tx.QueryRowContext(ctx, "SELECT email FROM users WHERE id=1").Scan(&email); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", errors.New("尚未创建管理员账号")
		}
		return "", err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE users SET password_hash=? WHERE id=1", string(hash)); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions"); err != nil {
		return "", err
	}
	recordSecurityAuditDB(ctx, tx, "cli_password_reset", "", "CLI")
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return email, nil
}

// DisableAdmin2FA clears TOTP secrets and recovery codes offline,
// invalidates all active sessions, and records a privacy-safe CLI audit event.
func DisableAdmin2FA(cfg Config) (string, error) {
	db, cleanup, err := openExistingForRecovery(cfg)
	if err != nil {
		return "", err
	}
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var email string
	if err := tx.QueryRowContext(ctx, "SELECT email FROM users WHERE id=1").Scan(&email); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", errors.New("尚未创建管理员账号")
		}
		return "", err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE users SET totp_secret='',totp_pending='',totp_last=0 WHERE id=1"); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM recovery_codes"); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions"); err != nil {
		return "", err
	}
	recordSecurityAuditDB(ctx, tx, "cli_2fa_disabled", "", "CLI")
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return email, nil
}
