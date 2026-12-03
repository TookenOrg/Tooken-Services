package database

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/ethereum/go-ethereum/common"
)

func GetTokenByName(ctx context.Context, tokenName string, emptyResultAllowed bool) (token *server.TokenInfos, err error) {
	query := `
        SELECT id, symbol, token_name, salt, address, nb_decimal, modular_compliance_addr, created_at
		FROM blk.token
        WHERE token_name = $1
    `

	tokenRow := &server.TokenInfos{}

	err = globals.DB.QueryRowContext(ctx, query, tokenName).Scan(
		&tokenRow.Id,
		&tokenRow.Symbol,
		&tokenRow.TokenName,
		&tokenRow.Salt,
		&tokenRow.Address,
		&tokenRow.NbDecimal,
		&tokenRow.ModularComplianceAddr,
		&tokenRow.CreatedAt,
	)
	if err != nil {
		if emptyResultAllowed && err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to select token for tokenName %s: %w", tokenName, err)
	}

	logger.LogDebug("Token found for tokenName %s: %s", tokenName, tokenRow.Address)

	token = tokenRow
	return
}

func GetTokenBySalt(ctx context.Context, salt string, emptyResultAllowed bool) (token *server.TokenInfos, err error) {
	query := `
        SELECT id, symbol, token_name, salt, address, nb_decimal, modular_compliance_addr, created_at
		FROM blk.token
        WHERE salt = $1
    `

	tokenRow := &server.TokenInfos{}

	err = globals.DB.QueryRowContext(ctx, query, salt).Scan(
		&tokenRow.Id,
		&tokenRow.Symbol,
		&tokenRow.TokenName,
		&tokenRow.Salt,
		&tokenRow.Address,
		&tokenRow.NbDecimal,
		&tokenRow.ModularComplianceAddr,
		&tokenRow.CreatedAt,
	)
	if err != nil {
		if emptyResultAllowed && err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to select token for salt %s: %w", salt, err)
	}

	logger.LogDebug("Token found for salt %s: %s", salt, tokenRow.Address)

	token = tokenRow
	return
}

func GetTokenByAddress(ctx context.Context, address string) (token *server.TokenInfos, err error) {
	if !common.IsHexAddress(address) {
		return nil, fmt.Errorf("not a valid ethereum address: %s", address)
	}

	query := `
        SELECT id, symbol, token_name, salt, address, nb_decimal, modular_compliance_addr, created_at
		FROM blk.token
        WHERE address = $1
    `

	tokenRow := &server.TokenInfos{}

	err = globals.DB.QueryRowContext(ctx, query, common.HexToAddress(address).Hex()).Scan(
		&tokenRow.Id,
		&tokenRow.Symbol,
		&tokenRow.TokenName,
		&tokenRow.Salt,
		&tokenRow.Address,
		&tokenRow.NbDecimal,
		&tokenRow.ModularComplianceAddr,
		&tokenRow.CreatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to select token for address %s: %w", address, err)
	}

	logger.LogDebug("Token found for address %s", address)

	token = tokenRow
	return
}

// InsertToken persists a newly created token. Columns are inferred from the SELECT
// queries above (symbol, token_name, address, nb_decimal, modular_compliance_addr);
// id and created_at are expected to default.
func InsertToken(ctx context.Context, symbol, tokenName, salt, address string, nbDecimal int, modularComplianceAddr string) (id int, err error) {
	query := `
        INSERT INTO blk.token
            (symbol, token_name, salt, address, nb_decimal, modular_compliance_addr)
        VALUES ($1, $2, $3, $4, $5, $6)
        RETURNING id
    `

	// blk.token.modular_compliance_addr is nullable with a CHECK that rejects any
	// value that is neither NULL nor a 0x-address — insert NULL instead of "".
	mcAddr := sql.NullString{String: modularComplianceAddr, Valid: modularComplianceAddr != ""}

	err = globals.DB.QueryRowContext(ctx, query, symbol, tokenName, salt, address, nbDecimal, mcAddr).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("failed to insert token %s: %w", tokenName, err)
	}

	return
}

// ListAllTokens returns every deployed security token recorded in blk.token,
// ordered from oldest to newest.
func ListAllTokens(ctx context.Context) ([]server.TokenInfos, error) {
	rows, err := globals.DB.QueryContext(ctx, `
		SELECT id, symbol, token_name, salt, address, nb_decimal, modular_compliance_addr, created_at
		FROM blk.token
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}
	defer rows.Close()

	var tokens []server.TokenInfos
	for rows.Next() {
		var row server.TokenInfos
		if err := rows.Scan(
			&row.Id,
			&row.Symbol,
			&row.TokenName,
			&row.Salt,
			&row.Address,
			&row.NbDecimal,
			&row.ModularComplianceAddr,
			&row.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan token row: %w", err)
		}
		tokens = append(tokens, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate tokens: %w", err)
	}
	return tokens, nil
}
