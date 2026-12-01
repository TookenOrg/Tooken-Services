package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/lib/pq"
)

// ErrContractRoleNotFound is returned (wrapped) by GetContractRoleByName when no row
// matches the requested contract name. Callers can use errors.Is to distinguish a
// genuine "not recorded yet" case from a real database failure.
var ErrContractRoleNotFound = errors.New("contract role not found")

type ContractDTO struct {
	ID           int64     `json:"id"`
	TxHash       string    `json:"tx_hash"`
	Address      string    `json:"address"`
	ContractName string    `json:"contract_name"`
	CreatedAt    time.Time `json:"created_at"`
}

func GetContractRoleByName(ctx context.Context, contractName string) (contract server.ContractDetails, err error) {

	query := `
        SELECT id, tx_hash, address, contract_name, created_at 
        FROM blk.contract_role
        WHERE contract_name = $1
        ORDER BY created_at DESC NULLS LAST
        LIMIT 1`

	var contractDB ContractDTO
	err = globals.DB.QueryRowContext(ctx, query, contractName).Scan(
		&contractDB.ID,
		&contractDB.TxHash,
		&contractDB.Address,
		&contractDB.ContractName,
		&contractDB.CreatedAt,
	)

	if err == sql.ErrNoRows {
		return server.ContractDetails{}, fmt.Errorf("contract '%s' not found: %w", contractName, ErrContractRoleNotFound)
	}
	if err != nil {
		return server.ContractDetails{}, fmt.Errorf("query failed: %w", err)
	}

	contract.Address = contractDB.Address
	contract.Name = contractName

	return contract, nil

}

// GetContractRoleTxHashByName returns the transaction hash recorded for a singleton
// contract role. It wraps ErrContractRoleNotFound when the role has not been persisted yet.
func GetContractRoleTxHashByName(ctx context.Context, contractName string) (string, error) {
	const query = `
        SELECT tx_hash
        FROM blk.contract_role
        WHERE contract_name = $1
        ORDER BY created_at DESC NULLS LAST
        LIMIT 1`

	var txHash string
	err := globals.DB.QueryRowContext(ctx, query, contractName).Scan(&txHash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("contract '%s' not found: %w", contractName, ErrContractRoleNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("query failed: %w", err)
	}
	return txHash, nil
}

// InsertContractRole persists a singleton contract address (factory, claim issuer,
// compliance module, shared IRS, ...) keyed by contractName so it can be resolved
// later via GetContractRoleByName. Columns are inferred from the SELECT queries
// above (tx_hash, address, contract_name); id and created_at are expected to default.
func InsertContractRole(ctx context.Context, txHash, address, contractName string) (id int64, err error) {
	query := `
        INSERT INTO blk.contract_role
            (tx_hash, address, contract_name)
        VALUES ($1, $2, $3)
        RETURNING id
    `

	err = globals.DB.QueryRowContext(ctx, query, txHash, address, contractName).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("failed to insert contract role %s: %w", contractName, err)
	}

	return
}

// contractRoleNameConstraint is the UNIQUE constraint on blk.contract_role
// (contract_name): one address per role.
const contractRoleNameConstraint = "contract_role_contract_name_key"

// IsContractRoleNameTaken reports whether err comes from InsertContractRole
// hitting a role that is already registered, i.e. another writer got there first.
func IsContractRoleNameTaken(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "23505" && pqErr.Constraint == contractRoleNameConstraint
}
