package sessionstore

import (
	"database/sql"
	"fmt"
	"log"
	"time"
)

type Config struct {
	CleanUpInterval time.Duration
	TableName       string
}

type PostgresStore struct {
	db          *sql.DB
	stopCleanup chan bool
	tableName   string
}

// New returns a new custom PostgresStore instance.
func New(db *sql.DB) *PostgresStore {
	return NewWithConfig(db, Config{
		CleanUpInterval: 5 * time.Minute,
		TableName:       "identity.sessions",
	})
}

// NewWithCleanupInterval returns a custom PostgresStore with a custom cleanup interval.
func NewWithCleanupInterval(db *sql.DB, cleanupInterval time.Duration) *PostgresStore {
	return NewWithConfig(db, Config{
		CleanUpInterval: cleanupInterval,
		TableName:       "identity.sessions",
	})
}

// NewWithConfig returns a custom PostgresStore using the provided config.
func NewWithConfig(db *sql.DB, config Config) *PostgresStore {
	if config.TableName == "" {
		config.TableName = "identity.sessions"
	}

	p := &PostgresStore{
		db:        db,
		tableName: config.TableName,
	}

	if config.CleanUpInterval > 0 {
		p.stopCleanup = make(chan bool)
		go p.startCleanup(config.CleanUpInterval)
	}

	return p
}

// Find retrieves session data only if the session is active, not expired,
// and NOT linked to a blocked or soft-deleted user.
func (p *PostgresStore) Find(token string) (b []byte, exists bool, err error) {
	query := fmt.Sprintf(`
		SELECT
			s.data 
		FROM %s s
		LEFT JOIN identity.user_sessions us
			ON s.token = us.token
		LEFT JOIN identity.users u
			ON us.user_id = u.user_id
		WHERE s.token = $1 
			AND current_timestamp < s.expiry
			AND (u.user_id IS NULL OR (u.is_deleted = FALSE AND u.status <> 'blocked'))
	`, p.tableName)

	row := p.db.QueryRow(query, token)
	err = row.Scan(&b)
	if err == sql.ErrNoRows {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	return b, true, nil
}

// Commit adds or updates session data, but strictly blocks the write if
// the token belongs to a blocked or soft-deleted user.
func (p *PostgresStore) Commit(token string, b []byte, expiry time.Time) error {
	var blockedOrDeleted bool
	checkQuery := `
		SELECT EXISTS (
			SELECT 1 
			FROM identity.user_sessions us
			JOIN identity.users u
				ON us.user_id = u.user_id
			WHERE us.token = $1 AND (u.is_deleted = TRUE OR u.status = 'blocked')
		)
	`
	err := p.db.QueryRow(checkQuery, token).Scan(&blockedOrDeleted)
	if err != nil {
		return fmt.Errorf("failed to verify user status during session commit: %w", err)
	}

	if blockedOrDeleted {
		_, _ = p.db.Exec(fmt.Sprintf("DELETE FROM %s WHERE token = $1", p.tableName), token)
		return fmt.Errorf("session commit rejected: user account is blocked or deleted")
	}

	_, err = p.db.Exec(
		fmt.Sprintf("INSERT INTO %s (token, data, expiry) VALUES ($1, $2, $3) ON CONFLICT (token) DO UPDATE SET data = EXCLUDED.data, expiry = EXCLUDED.expiry", p.tableName),
		token,
		b,
		expiry,
	)
	return err
}

// Delete removes a session token and corresponding data.
func (p *PostgresStore) Delete(token string) error {
	_, err := p.db.Exec(fmt.Sprintf("DELETE FROM %s WHERE token = $1", p.tableName), token)
	return err
}

// All returns all active sessions, filtering out any linked to blocked or deleted users.
func (p *PostgresStore) All() (map[string][]byte, error) {
	query := fmt.Sprintf(`
		SELECT s.token, s.data 
		FROM %s s
		LEFT JOIN identity.user_sessions us ON s.token = us.token
		LEFT JOIN identity.users u ON us.user_id = u.user_id
		WHERE current_timestamp < s.expiry
		  AND (u.user_id IS NULL OR (u.is_deleted = FALSE AND u.status <> 'blocked'))
	`, p.tableName)

	rows, err := p.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	sessions := make(map[string][]byte)
	for rows.Next() {
		var (
			token string
			data  []byte
		)
		if err = rows.Scan(&token, &data); err != nil {
			return nil, err
		}
		sessions[token] = data
	}

	if err = rows.Err(); err != nil {
		return nil, err
	}

	return sessions, nil
}

func (p *PostgresStore) startCleanup(interval time.Duration) {
	ticker := time.NewTicker(interval)
	for {
		select {
		case <-ticker.C:
			if err := p.deleteExpired(); err != nil {
				log.Println("session cleanup error:", err)
			}
		case <-p.stopCleanup:
			ticker.Stop()
			return
		}
	}
}

func (p *PostgresStore) StopCleanup() {
	if p.stopCleanup != nil {
		p.stopCleanup <- true
	}
}

func (p *PostgresStore) deleteExpired() error {
	_, err := p.db.Exec(fmt.Sprintf("DELETE FROM %s WHERE expiry < current_timestamp", p.tableName))
	return err
}
