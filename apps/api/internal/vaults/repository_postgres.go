package vaults

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/msbutt1/DevOps-Secrets-Manager/apps/api/internal/storage"
)

type postgresRepository struct {
	pool storage.Querier
}

// NewPostgresRepository creates a new PostgreSQL-backed vault repository
func NewPostgresRepository(pool *pgxpool.Pool) Repository {
	return &postgresRepository{
		pool: pool,
	}
}

// WithTx returns a repository that runs its queries in the transaction.
func (r *postgresRepository) WithTx(tx pgx.Tx) Repository {
	return &postgresRepository{pool: tx}
}

// Create inserts a new vault into the database
func (r *postgresRepository) Create(ctx context.Context, vault *Vault) error {
	query := `
		INSERT INTO vaults (id, organization_id, name, description, encrypted_dek, kek_version, created_by, created_at, updated_at)
		VALUES (COALESCE($1, gen_random_uuid()), $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id, created_at, updated_at
	`

	err := r.pool.QueryRow(
		ctx,
		query,
		vault.ID,
		vault.OrganizationID,
		vault.Name,
		vault.Description,
		vault.EncryptedDEK,
		vault.KEKVersion,
		vault.CreatedBy,
		vault.CreatedAt,
		vault.UpdatedAt,
	).Scan(&vault.ID, &vault.CreatedAt, &vault.UpdatedAt)

	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrDuplicate
		}
		return fmt.Errorf("failed to create vault: %w", err)
	}

	return nil
}

// GetByID retrieves a vault by its ID
func (r *postgresRepository) GetByID(ctx context.Context, id uuid.UUID) (*Vault, error) {
	query := `
		SELECT id, organization_id, name, description, encrypted_dek, kek_version, created_by, created_at, updated_at, deleted_at
		FROM vaults
		WHERE id = $1 AND deleted_at IS NULL
	`

	var vault Vault
	err := r.pool.QueryRow(ctx, query, id).Scan(
		&vault.ID,
		&vault.OrganizationID,
		&vault.Name,
		&vault.Description,
		&vault.EncryptedDEK,
		&vault.KEKVersion,
		&vault.CreatedBy,
		&vault.CreatedAt,
		&vault.UpdatedAt,
		&vault.DeletedAt,
	)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("failed to get vault by id: %w", err)
	}

	return &vault, nil
}

// GetByOrganizationID retrieves all non-deleted vaults for an organization
func (r *postgresRepository) GetByOrganizationID(ctx context.Context, orgID uuid.UUID) ([]*Vault, error) {
	query := `
		SELECT id, organization_id, name, description, encrypted_dek, kek_version, created_by, created_at, updated_at, deleted_at
		FROM vaults
		WHERE organization_id = $1 AND deleted_at IS NULL
		ORDER BY created_at DESC
	`

	rows, err := r.pool.Query(ctx, query, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to get vaults by organization id: %w", err)
	}
	defer rows.Close()

	var vaults []*Vault
	for rows.Next() {
		var vault Vault
		err := rows.Scan(
			&vault.ID,
			&vault.OrganizationID,
			&vault.Name,
			&vault.Description,
			&vault.EncryptedDEK,
			&vault.KEKVersion,
			&vault.CreatedBy,
			&vault.CreatedAt,
			&vault.UpdatedAt,
			&vault.DeletedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan vault: %w", err)
		}
		vaults = append(vaults, &vault)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating vaults: %w", err)
	}

	return vaults, nil
}

// Update changes a vault's name and description. The data key is deliberately not written:
// key rotation replaces it under a row lock, and an update based on an earlier read must not
// put the old wrapped key back.
func (r *postgresRepository) Update(ctx context.Context, vault *Vault) error {
	query := `
		UPDATE vaults
		SET name = $2, description = $3, updated_at = $4
		WHERE id = $1 AND deleted_at IS NULL
		RETURNING updated_at
	`

	err := r.pool.QueryRow(
		ctx,
		query,
		vault.ID,
		vault.Name,
		vault.Description,
		vault.UpdatedAt,
	).Scan(&vault.UpdatedAt)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrDuplicate
		}
		return fmt.Errorf("failed to update vault: %w", err)
	}

	return nil
}

// Delete soft deletes a vault by setting its deleted_at timestamp
func (r *postgresRepository) Delete(ctx context.Context, id uuid.UUID) error {
	query := `
		UPDATE vaults
		SET deleted_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
	`

	result, err := r.pool.Exec(ctx, query, id)
	if err != nil {
		return fmt.Errorf("failed to delete vault: %w", err)
	}

	if result.RowsAffected() == 0 {
		return ErrNotFound
	}

	return nil
}

// LockMode is how strongly a transaction holds a vault.
type LockMode string

const (
	// LockKeyShare is for work that only needs the vault to stay.
	LockKeyShare LockMode = "FOR KEY SHARE"
	// LockShare also keeps the data key from changing, for writing values.
	LockShare LockMode = "FOR SHARE"
	// LockWrite is for changing the vault or its members, one at a time.
	LockWrite LockMode = "FOR NO KEY UPDATE"
)

// Lock takes a vault's row lock and returns it as it is once the lock is held. It is taken before
// the rows of the vault and before the audit log. A wait of more than a few seconds, usually for a
// key rotation, fails with lock_not_available (55P03).
func Lock(ctx context.Context, tx pgx.Tx, id uuid.UUID, mode LockMode) (*Vault, error) {
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '4s'`); err != nil {
		return nil, fmt.Errorf("set lock timeout: %w", err)
	}
	var vault Vault
	err := tx.QueryRow(ctx, `
		SELECT id, organization_id, name, description, encrypted_dek, kek_version, created_by, created_at, updated_at, deleted_at
		FROM vaults
		WHERE id = $1 AND deleted_at IS NULL `+string(mode), id).Scan(
		&vault.ID, &vault.OrganizationID, &vault.Name, &vault.Description, &vault.EncryptedDEK,
		&vault.KEKVersion, &vault.CreatedBy, &vault.CreatedAt, &vault.UpdatedAt, &vault.DeletedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock vault: %w", err)
	}
	return &vault, nil
}
