-- 000032: payout wallets, external wallet challenges, on-chain refund hashes,
-- Base chain definitions, and block-cursor persistence for the event watcher.

INSERT INTO blk.chains (id, name, network, is_evm, rpc_url, explorer_url, native_symbol) VALUES
    (8453,  'Base',         'mainnet', true, NULL, 'https://basescan.org',         'ETH'),
    (84532, 'Base Sepolia', 'testnet', true, NULL, 'https://sepolia.basescan.org', 'ETH')
ON CONFLICT (id) DO NOTHING;

ALTER TABLE ass.issuer ADD COLUMN IF NOT EXISTS wallet_address varchar(42);
ALTER TABLE ass.issuer DROP CONSTRAINT IF EXISTS issuer_wallet_address_ck;
ALTER TABLE ass.issuer ADD CONSTRAINT issuer_wallet_address_ck
    CHECK (wallet_address IS NULL OR wallet_address ~ '^0x[0-9a-fA-F]{40}$');

COMMENT ON COLUMN ass.issuer.wallet_address IS
    'Default EIP-55 EVM wallet receiving net primary-issuance proceeds for assets issued by this vehicle, unless overridden per asset.';
COMMENT ON CONSTRAINT issuer_wallet_address_ck ON ass.issuer IS
    'When set, wallet_address is 0x followed by 40 hexadecimal digits; EIP-55 canonicalisation is enforced by the service layer.';

ALTER TABLE ass.real_estate_shares_config ADD COLUMN IF NOT EXISTS payout_wallet_address varchar(42);
ALTER TABLE ass.real_estate_shares_config DROP CONSTRAINT IF EXISTS real_estate_shares_config_payout_wallet_ck;
ALTER TABLE ass.real_estate_shares_config ADD CONSTRAINT real_estate_shares_config_payout_wallet_ck
    CHECK (payout_wallet_address IS NULL OR payout_wallet_address ~ '^0x[0-9a-fA-F]{40}$');

COMMENT ON COLUMN ass.real_estate_shares_config.payout_wallet_address IS
    'Optional asset-level EIP-55 wallet overriding ass.issuer.wallet_address for primary-issuance proceeds of this compartment.';
COMMENT ON CONSTRAINT real_estate_shares_config_payout_wallet_ck ON ass.real_estate_shares_config IS
    'When set, payout_wallet_address is 0x followed by 40 hexadecimal digits.';

ALTER TABLE iss.issuance_orders ADD COLUMN IF NOT EXISTS payout_wallet_address varchar(42);
ALTER TABLE iss.issuance_orders DROP CONSTRAINT IF EXISTS issuance_orders_payout_wallet_ck;
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_payout_wallet_ck
    CHECK (payout_wallet_address IS NULL OR payout_wallet_address ~ '^0x[0-9a-fA-F]{40}$');

ALTER TABLE iss.issuance_order_payments ADD COLUMN IF NOT EXISTS log_index integer;
ALTER TABLE iss.issuance_order_payments DROP CONSTRAINT IF EXISTS issuance_order_payments_log_index_ck;
ALTER TABLE iss.issuance_order_payments ADD CONSTRAINT issuance_order_payments_log_index_ck
    CHECK (log_index IS NULL OR (provider = 'ONCHAIN' AND log_index >= 0));

DROP INDEX IF EXISTS iss.issuance_order_payments_tx_hash_uidx;
CREATE UNIQUE INDEX issuance_order_payments_tx_hash_uidx
    ON iss.issuance_order_payments (tx_hash, COALESCE(log_index, -1))
    WHERE tx_hash IS NOT NULL;

COMMENT ON COLUMN iss.issuance_order_payments.log_index IS
    'Zero-based event index within the transaction receipt for ONCHAIN payments and refunds, allowing distinct events in a batched smart-wallet transaction to coexist while remaining idempotent on replay.';
COMMENT ON CONSTRAINT issuance_order_payments_log_index_ck ON iss.issuance_order_payments IS
    'When set, log_index belongs to an ONCHAIN row and is a non-negative receipt log position.';

ALTER TABLE iss.issuance_orders ADD COLUMN IF NOT EXISTS refund_tx_hash varchar(66);
ALTER TABLE iss.issuance_orders DROP CONSTRAINT IF EXISTS issuance_orders_refund_tx_hash_ck;
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_refund_tx_hash_ck
    CHECK (refund_tx_hash IS NULL OR refund_tx_hash ~ '^0x[0-9a-fA-F]{64}$');

ALTER TABLE iss.issuance_orders ADD COLUMN IF NOT EXISTS delivery_tx_nonce bigint;
ALTER TABLE iss.issuance_orders DROP CONSTRAINT IF EXISTS issuance_orders_delivery_tx_nonce_ck;
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_delivery_tx_nonce_ck
    CHECK (delivery_tx_nonce IS NULL OR delivery_tx_nonce >= 0);

ALTER TABLE iss.issuance_orders ADD COLUMN IF NOT EXISTS delivery_raw_tx bytea;

ALTER TABLE iss.issuance_orders ADD COLUMN IF NOT EXISTS reversal_tx_nonce bigint;
ALTER TABLE iss.issuance_orders DROP CONSTRAINT IF EXISTS issuance_orders_reversal_tx_nonce_ck;
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_reversal_tx_nonce_ck
    CHECK (reversal_tx_nonce IS NULL OR reversal_tx_nonce >= 0);

ALTER TABLE iss.issuance_orders ADD COLUMN IF NOT EXISTS reversal_raw_tx bytea;

DROP INDEX IF EXISTS iss.issuance_orders_refund_tx_hash_uidx;
CREATE INDEX IF NOT EXISTS issuance_orders_refund_tx_hash_idx
    ON iss.issuance_orders (refund_tx_hash) WHERE refund_tx_hash IS NOT NULL;

COMMENT ON COLUMN iss.issuance_orders.payout_wallet_address IS
    'Resolved payout wallet (COALESCE of shares_config.payout_wallet_address and issuer.wallet_address) frozen when the order is placed, so later issuer edits cannot redirect funds of an existing order.';
COMMENT ON CONSTRAINT issuance_orders_payout_wallet_ck ON iss.issuance_orders IS
    'When set, payout_wallet_address is 0x followed by 40 hexadecimal digits.';
COMMENT ON COLUMN iss.issuance_orders.refund_tx_hash IS
    'Transaction hash of an on-chain escrow refund or emergency reclaim. NULL for orders that were not refunded on-chain.';
COMMENT ON CONSTRAINT issuance_orders_refund_tx_hash_ck ON iss.issuance_orders IS
    'A transaction hash, when present, is 0x followed by 64 hexadecimal digits.';
COMMENT ON COLUMN iss.issuance_orders.delivery_tx_nonce IS
    'Platform signer nonce bound to an in-flight non-idempotent delivery mint, cleared once confirmed or proven excluded on-chain.';
COMMENT ON COLUMN iss.issuance_orders.delivery_raw_tx IS
    'Signed RLP transaction bytes for an in-flight non-idempotent delivery mint so retries re-broadcast the exact same transaction instead of signing a second mint.';
COMMENT ON COLUMN iss.issuance_orders.reversal_tx_nonce IS
    'Platform signer nonce bound to an in-flight share-reversal burn, cleared once confirmed or proven excluded on-chain.';
COMMENT ON COLUMN iss.issuance_orders.reversal_raw_tx IS
    'Signed RLP transaction bytes for an in-flight share-reversal burn so retries re-broadcast the exact same transaction instead of signing a second burn.';

CREATE TABLE IF NOT EXISTS blk.escrow_surplus_refunds (
    id                bigint GENERATED ALWAYS AS IDENTITY,
    order_id          bigint      NOT NULL,
    order_reference   varchar(64) NOT NULL,
    deposit_tx_hash   varchar(66) NOT NULL,
    deposit_log_index integer,
    refund_tx_hash    varchar(66),
    status            varchar(20) NOT NULL DEFAULT 'PENDING',
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE blk.escrow_surplus_refunds DROP CONSTRAINT IF EXISTS escrow_surplus_refunds_pkey;
ALTER TABLE blk.escrow_surplus_refunds ADD CONSTRAINT escrow_surplus_refunds_pkey PRIMARY KEY (id);

ALTER TABLE blk.escrow_surplus_refunds DROP CONSTRAINT IF EXISTS escrow_surplus_refunds_order_id_fkey;
ALTER TABLE blk.escrow_surplus_refunds ADD CONSTRAINT escrow_surplus_refunds_order_id_fkey
    FOREIGN KEY (order_id) REFERENCES iss.issuance_orders(id) ON DELETE RESTRICT;

ALTER TABLE blk.escrow_surplus_refunds DROP CONSTRAINT IF EXISTS escrow_surplus_refunds_deposit_tx_ck;
ALTER TABLE blk.escrow_surplus_refunds ADD CONSTRAINT escrow_surplus_refunds_deposit_tx_ck
    CHECK (deposit_tx_hash ~ '^0x[0-9a-fA-F]{64}$');

ALTER TABLE blk.escrow_surplus_refunds DROP CONSTRAINT IF EXISTS escrow_surplus_refunds_log_index_ck;
ALTER TABLE blk.escrow_surplus_refunds ADD CONSTRAINT escrow_surplus_refunds_log_index_ck
    CHECK (deposit_log_index IS NULL OR deposit_log_index >= 0);

ALTER TABLE blk.escrow_surplus_refunds DROP CONSTRAINT IF EXISTS escrow_surplus_refunds_refund_tx_ck;
ALTER TABLE blk.escrow_surplus_refunds ADD CONSTRAINT escrow_surplus_refunds_refund_tx_ck
    CHECK (refund_tx_hash IS NULL OR refund_tx_hash ~ '^0x[0-9a-fA-F]{64}$');

ALTER TABLE blk.escrow_surplus_refunds DROP CONSTRAINT IF EXISTS escrow_surplus_refunds_status_ck;
ALTER TABLE blk.escrow_surplus_refunds ADD CONSTRAINT escrow_surplus_refunds_status_ck
    CHECK (status IN ('PENDING', 'REFUNDED'));

DROP INDEX IF EXISTS blk.escrow_surplus_refunds_deposit_uidx;
CREATE UNIQUE INDEX escrow_surplus_refunds_deposit_uidx
    ON blk.escrow_surplus_refunds (deposit_tx_hash, COALESCE(deposit_log_index, -1));

CREATE INDEX IF NOT EXISTS escrow_surplus_refunds_pending_idx
    ON blk.escrow_surplus_refunds (updated_at, id)
    WHERE status = 'PENDING';

COMMENT ON TABLE blk.escrow_surplus_refunds IS
    'Durable recovery ledger for on-chain escrow deposits arriving on orders already paid off-chain or closed, guaranteeing automatic refund across restarts.';

CREATE TABLE IF NOT EXISTS blk.wallet_challenge (
    id                    bigint GENERATED ALWAYS AS IDENTITY,
    user_id               bigint       NOT NULL,
    wallet_address        varchar(42)  NOT NULL,
    nonce                 varchar(66)  NOT NULL,
    message               text         NOT NULL,
    expires_at            timestamptz  NOT NULL,
    reserved_at           timestamptz,
    onchain_started       boolean      NOT NULL DEFAULT false,
    source_wallet_address varchar(42),
    consumed_at           timestamptz,
    created_at            timestamptz  NOT NULL DEFAULT now()
);

ALTER TABLE blk.wallet_challenge ADD COLUMN IF NOT EXISTS onchain_started boolean NOT NULL DEFAULT false;
ALTER TABLE blk.wallet_challenge ADD COLUMN IF NOT EXISTS source_wallet_address varchar(42);

ALTER TABLE blk.wallet_challenge DROP CONSTRAINT IF EXISTS wallet_challenge_pkey;
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_pkey PRIMARY KEY (id);

ALTER TABLE blk.wallet_challenge DROP CONSTRAINT IF EXISTS wallet_challenge_user_id_fkey;
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES usr.users(id) ON DELETE RESTRICT;

ALTER TABLE blk.wallet_challenge DROP CONSTRAINT IF EXISTS wallet_challenge_nonce_uk;
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_nonce_uk UNIQUE (nonce);

ALTER TABLE blk.wallet_challenge DROP CONSTRAINT IF EXISTS wallet_challenge_address_ck;
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_address_ck
    CHECK (wallet_address ~ '^0x[0-9a-fA-F]{40}$');

ALTER TABLE blk.wallet_challenge DROP CONSTRAINT IF EXISTS wallet_challenge_source_address_ck;
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_source_address_ck
    CHECK (source_wallet_address IS NULL OR source_wallet_address ~ '^0x[0-9a-fA-F]{40}$');

ALTER TABLE blk.wallet_challenge DROP CONSTRAINT IF EXISTS wallet_challenge_nonce_ck;
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_nonce_ck
    CHECK (nonce ~ '^0x[0-9a-fA-F]{64}$');

ALTER TABLE blk.wallet_challenge DROP CONSTRAINT IF EXISTS wallet_challenge_expiry_ck;
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_expiry_ck
    CHECK (expires_at > created_at);

CREATE INDEX IF NOT EXISTS wallet_challenge_user_idx
    ON blk.wallet_challenge (user_id, created_at DESC);

COMMENT ON TABLE blk.wallet_challenge IS
    'Single-use EIP-191 ownership challenges signed by investors to bind an external EVM wallet to their account.';
COMMENT ON COLUMN blk.wallet_challenge.nonce IS
    '32 random bytes encoded as 0x plus 64 hex digits, consumed at most once before expires_at.';
COMMENT ON COLUMN blk.wallet_challenge.reserved_at IS
    'Timestamp set under wallet lock before starting on-chain wallet rotation so slow block confirmation cannot expire the challenge mid-flight.';
COMMENT ON COLUMN blk.wallet_challenge.onchain_started IS
    'True once on-chain identity or ERC-3643 balance migration has started, pinning the user to completing this target wallet rotation even if the process restarts.';
COMMENT ON COLUMN blk.wallet_challenge.source_wallet_address IS
    'Previous active wallet recorded before on-chain balance migration begins so interrupted rotations can be resumed deterministically.';

CREATE TABLE IF NOT EXISTS blk.chain_cursor (
    cursor_name      text        NOT NULL,
    chain_id         bigint      NOT NULL,
    contract_address varchar(42) NOT NULL,
    last_block       bigint      NOT NULL,
    updated_at       timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE blk.chain_cursor DROP CONSTRAINT IF EXISTS chain_cursor_pkey;
ALTER TABLE blk.chain_cursor ADD CONSTRAINT chain_cursor_pkey PRIMARY KEY (cursor_name);

ALTER TABLE blk.chain_cursor DROP CONSTRAINT IF EXISTS chain_cursor_name_ck;
ALTER TABLE blk.chain_cursor ADD CONSTRAINT chain_cursor_name_ck
    CHECK (length(btrim(cursor_name)) > 0);

ALTER TABLE blk.chain_cursor DROP CONSTRAINT IF EXISTS chain_cursor_chain_id_ck;
ALTER TABLE blk.chain_cursor ADD CONSTRAINT chain_cursor_chain_id_ck
    CHECK (chain_id > 0);

ALTER TABLE blk.chain_cursor DROP CONSTRAINT IF EXISTS chain_cursor_contract_address_ck;
ALTER TABLE blk.chain_cursor ADD CONSTRAINT chain_cursor_contract_address_ck
    CHECK (contract_address ~ '^0x[0-9a-fA-F]{40}$');

ALTER TABLE blk.chain_cursor DROP CONSTRAINT IF EXISTS chain_cursor_last_block_ck;
ALTER TABLE blk.chain_cursor ADD CONSTRAINT chain_cursor_last_block_ck
    CHECK (last_block >= 0);

COMMENT ON TABLE blk.chain_cursor IS
    'Last fully reconciled block number per on-chain event watcher, enabling gapless catch-up via eth_getLogs after restarts or WebSocket disconnects.';
COMMENT ON COLUMN blk.chain_cursor.contract_address IS
    'EIP-55 address of the watched contract; redeploying to a new address resets the cursor for that watcher.';
COMMENT ON COLUMN blk.chain_cursor.last_block IS
    'Highest block number whose relevant logs have all been processed idempotently.';

CREATE TABLE IF NOT EXISTS blk.chain_event_quarantine (
    id               bigint GENERATED ALWAYS AS IDENTITY,
    cursor_name      text        NOT NULL,
    chain_id         bigint      NOT NULL,
    contract_address varchar(42) NOT NULL,
    block_number     bigint      NOT NULL,
    block_hash       varchar(66) NOT NULL,
    tx_hash          varchar(66) NOT NULL,
    log_index        integer     NOT NULL,
    order_key_hex    varchar(66),
    topics           text[]      NOT NULL,
    data_hex         text        NOT NULL,
    last_error       text        NOT NULL,
    attempts         integer     NOT NULL DEFAULT 1,
    resolved_at      timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE blk.chain_event_quarantine ADD COLUMN IF NOT EXISTS block_hash varchar(66)
    NOT NULL DEFAULT '0x0000000000000000000000000000000000000000000000000000000000000000';
ALTER TABLE blk.chain_event_quarantine ALTER COLUMN block_hash DROP DEFAULT;
ALTER TABLE blk.chain_event_quarantine ADD COLUMN IF NOT EXISTS order_key_hex varchar(66);

ALTER TABLE blk.chain_event_quarantine DROP CONSTRAINT IF EXISTS chain_event_quarantine_pkey;
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_pkey PRIMARY KEY (id);

ALTER TABLE blk.chain_event_quarantine DROP CONSTRAINT IF EXISTS chain_event_quarantine_event_uk;
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_event_uk
    UNIQUE (chain_id, block_hash, tx_hash, log_index);

ALTER TABLE blk.chain_event_quarantine DROP CONSTRAINT IF EXISTS chain_event_quarantine_chain_id_ck;
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_chain_id_ck
    CHECK (chain_id > 0);

ALTER TABLE blk.chain_event_quarantine DROP CONSTRAINT IF EXISTS chain_event_quarantine_contract_address_ck;
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_contract_address_ck
    CHECK (contract_address ~ '^0x[0-9a-fA-F]{40}$');

ALTER TABLE blk.chain_event_quarantine DROP CONSTRAINT IF EXISTS chain_event_quarantine_block_hash_ck;
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_block_hash_ck
    CHECK (block_hash ~ '^0x[0-9a-fA-F]{64}$');

ALTER TABLE blk.chain_event_quarantine DROP CONSTRAINT IF EXISTS chain_event_quarantine_tx_hash_ck;
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_tx_hash_ck
    CHECK (tx_hash ~ '^0x[0-9a-fA-F]{64}$');

ALTER TABLE blk.chain_event_quarantine DROP CONSTRAINT IF EXISTS chain_event_quarantine_order_key_ck;
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_order_key_ck
    CHECK (order_key_hex IS NULL OR order_key_hex ~ '^0x[0-9a-fA-F]{64}$');

ALTER TABLE blk.chain_event_quarantine DROP CONSTRAINT IF EXISTS chain_event_quarantine_block_ck;
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_block_ck
    CHECK (block_number >= 0 AND log_index >= 0 AND attempts >= 1);

DROP INDEX IF EXISTS blk.chain_event_quarantine_unresolved_idx;
CREATE INDEX chain_event_quarantine_unresolved_idx
    ON blk.chain_event_quarantine (cursor_name, chain_id, updated_at, id)
    WHERE resolved_at IS NULL;

CREATE INDEX IF NOT EXISTS chain_event_quarantine_order_key_idx
    ON blk.chain_event_quarantine (cursor_name, chain_id, order_key_hex, block_number, log_index)
    WHERE resolved_at IS NULL AND order_key_hex IS NOT NULL;

COMMENT ON TABLE blk.chain_event_quarantine IS
    'Durable dead-letter store for on-chain logs that repeatedly fail ingestion so head scanning can advance after bounded retries without losing raw event payloads.';
