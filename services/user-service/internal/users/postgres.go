package users

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"github.com/exaring/otelpgx"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schemaSQL string

// PostgresStore is the production Store, backed by a pgx connection pool.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore opens a connection pool to Postgres.
func NewPostgresStore(ctx context.Context, databaseURL string) (*PostgresStore, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse postgres URL: %w", err)
	}
	cfg.ConnConfig.Tracer = otelpgx.NewTracer() // a span per SQL query
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open postgres pool: %w", err)
	}
	return &PostgresStore{pool: pool}, nil
}

// Migrate applies the embedded schema idempotently.
//
// Every pod runs it at startup. Two pods starting on a brand-new database would race on
// CREATE ... IF NOT EXISTS (both see "missing", one fails), so the schema is applied inside a
// transaction holding a Postgres advisory lock: pods take turns, and the second finds it done.
func (s *PostgresStore) Migrate(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", migrateLockKey); err != nil {
			return fmt.Errorf("migrate lock: %w", err)
		}
		if _, err := tx.Exec(ctx, schemaSQL); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		return nil
	})
}

// migrateLockKey names user-service's migration lock (any constant unique to this service).
const migrateLockKey int64 = 7_201_001

// Close closes the underlying connection pool.
func (s *PostgresStore) Close() { s.pool.Close() }

// Ping verifies database connectivity.
func (s *PostgresStore) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func mapPgError(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	switch pgErr.Code {
	case "23505":
		return ErrUsernameTaken
	case "22P02":
		return ErrInvalidID
	case "23503":
		return ErrNotFound
	case "23514":
		return ErrSelfFollow
	default:
		return err
	}
}

// EnsureUser creates the profile for id unless it already exists, then returns the stored one.
// Two first calls for the same user at the same instant (two tabs) can both try the INSERT:
// ON CONFLICT (id) doesn't cover the second one, which trips the UNIQUE(username) index instead.
// So a username clash is only "taken" if no row exists for this id; otherwise the other call won.
func (s *PostgresStore) EnsureUser(ctx context.Context, id, username, displayName string) (User, error) {
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO users.users (id, username, display_name) VALUES ($1, $2, $3) ON CONFLICT (id) DO NOTHING`,
		id, username, displayName,
	); err != nil {
		mapped := mapPgError(err)
		if errors.Is(mapped, ErrUsernameTaken) {
			if u, getErr := s.GetUser(ctx, id); getErr == nil {
				return u, nil
			}
			return User{}, ErrUsernameTaken
		}
		if errors.Is(mapped, ErrInvalidID) {
			return User{}, mapped
		}
		return User{}, fmt.Errorf("insert user: %w", mapped)
	}
	return s.GetUser(ctx, id)
}

// GetUser fetches a single user by UUID.
func (s *PostgresStore) GetUser(ctx context.Context, id string) (User, error) {
	var u User
	err := s.pool.QueryRow(ctx,
		`SELECT id::text, username, display_name, created_at FROM users.users WHERE id = $1`,
		id,
	).Scan(&u.ID, &u.Username, &u.DisplayName, &u.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, ErrNotFound
		}
		mapped := mapPgError(err)
		if errors.Is(mapped, ErrInvalidID) {
			return User{}, ErrInvalidID
		}
		return User{}, fmt.Errorf("get user: %w", mapped)
	}
	return u, nil
}

// ListUsers returns up to limit users ordered newest first.
func (s *PostgresStore) ListUsers(ctx context.Context, limit int) ([]User, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, username, display_name, created_at
		 FROM users.users ORDER BY created_at DESC, id DESC LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	out := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// Follow creates a follower -> followee edge idempotently and reports whether a new row was inserted.
func (s *PostgresStore) Follow(ctx context.Context, followerID, followeeID string) (time.Time, bool, error) {
	if followerID == followeeID {
		return time.Time{}, false, ErrSelfFollow
	}
	var createdAt time.Time
	err := s.pool.QueryRow(ctx,
		`INSERT INTO users.follows (follower_id, followee_id) VALUES ($1, $2)
		 ON CONFLICT DO NOTHING RETURNING created_at`,
		followerID, followeeID,
	).Scan(&createdAt)
	if err != nil {
		// Check ErrNoRows before mapPgError: ON CONFLICT DO NOTHING returns 0 rows when already following.
		if errors.Is(err, pgx.ErrNoRows) {
			return time.Time{}, false, nil
		}
		mapped := mapPgError(err)
		if errors.Is(mapped, ErrInvalidID) || errors.Is(mapped, ErrNotFound) || errors.Is(mapped, ErrSelfFollow) {
			return time.Time{}, false, mapped
		}
		return time.Time{}, false, fmt.Errorf("follow: %w", mapped)
	}
	return createdAt, true, nil
}

// Unfollow deletes a follower -> followee edge idempotently.
func (s *PostgresStore) Unfollow(ctx context.Context, followerID, followeeID string) error {
	_, err := s.pool.Exec(ctx,
		`DELETE FROM users.follows WHERE follower_id = $1 AND followee_id = $2`,
		followerID, followeeID,
	)
	if err != nil {
		mapped := mapPgError(err)
		if errors.Is(mapped, ErrInvalidID) {
			return ErrInvalidID
		}
		return fmt.Errorf("unfollow: %w", mapped)
	}
	return nil
}

// ListFollowerIDs returns the UUIDs of all users following userID.
func (s *PostgresStore) ListFollowerIDs(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT follower_id::text FROM users.follows WHERE followee_id = $1 ORDER BY created_at DESC, follower_id ASC`,
		userID,
	)
	if err != nil {
		mapped := mapPgError(err)
		if errors.Is(mapped, ErrInvalidID) {
			return nil, ErrInvalidID
		}
		return nil, fmt.Errorf("list followers: %w", mapped)
	}
	defer rows.Close()

	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan follower id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		mapped := mapPgError(err)
		if errors.Is(mapped, ErrInvalidID) {
			return nil, ErrInvalidID
		}
		return nil, fmt.Errorf("list followers: %w", mapped)
	}
	return ids, nil
}
