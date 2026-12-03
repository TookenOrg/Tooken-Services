-- Rollback of 000032.
--
-- Refuses to run when any order carries a refund_tx_hash or frozen
-- payout_wallet_address, so on-chain settlement and refund records are never
-- silently dropped.

DO $$
DECLARE
    bad text;
    dup text;
BEGIN
    SELECT string_agg(COALESCE(order_reference, 'id ' || id::text), ', ' ORDER BY id)
    INTO bad
    FROM iss.issuance_orders
    WHERE refund_tx_hash IS NOT NULL
       OR payout_wallet_address IS NOT NULL;

    IF bad IS NOT NULL THEN
        RAISE EXCEPTION
            '000032 down refused: iss.issuance_orders row(s) [%] carry payout_wallet_address or refund_tx_hash. '
            'Archive or clear those rows before rolling back.',
            bad;
    END IF;

    IF EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = 'iss'
          AND table_name = 'issuance_orders'
          AND column_name = 'delivery_raw_tx'
    ) THEN
        EXECUTE $q$
            SELECT string_agg(COALESCE(order_reference, 'id ' || id::text), ', ' ORDER BY id)
            FROM iss.issuance_orders
            WHERE delivery_raw_tx IS NOT NULL
               OR reversal_raw_tx IS NOT NULL
        $q$ INTO bad;

        IF bad IS NOT NULL THEN
            RAISE EXCEPTION
                '000032 down refused: iss.issuance_orders row(s) [%] carry in-flight raw transactions. '
                'Reconcile or clear those rows before rolling back.',
                bad;
        END IF;
    END IF;

    IF to_regclass('blk.escrow_surplus_refunds') IS NOT NULL THEN
        SELECT string_agg(order_reference || ':' || deposit_tx_hash, ', ' ORDER BY id)
        INTO bad
        FROM blk.escrow_surplus_refunds;

        IF bad IS NOT NULL THEN
            RAISE EXCEPTION
                '000032 down refused: blk.escrow_surplus_refunds holds surplus deposit record(s) [%]. '
                'Archive those rows before rolling back.',
                bad;
        END IF;
    END IF;

    IF EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = 'blk'
          AND table_name = 'wallet_challenge'
          AND column_name = 'onchain_started'
    ) THEN
        EXECUTE $q$
            SELECT string_agg(wallet_address, ', ' ORDER BY id)
            FROM blk.wallet_challenge
            WHERE onchain_started = true
              AND consumed_at IS NULL
        $q$ INTO bad;

        IF bad IS NOT NULL THEN
            RAISE EXCEPTION
                '000032 down refused: blk.wallet_challenge holds unfinished on-chain rotation(s) [%]. '
                'Complete those rotations before rolling back.',
                bad;
        END IF;
    END IF;

    SELECT string_agg(tx_hash, ', ' ORDER BY tx_hash)
    INTO dup
    FROM (
        SELECT tx_hash
        FROM iss.issuance_order_payments
        WHERE tx_hash IS NOT NULL
        GROUP BY tx_hash
        HAVING count(*) > 1
    ) d;

    IF dup IS NOT NULL THEN
        RAISE EXCEPTION
            '000032 down refused: iss.issuance_order_payments shares tx_hash [%] across batched events. '
            'Archive those rows before restoring the single-tx unique index.',
            dup;
    END IF;

    IF to_regclass('blk.chain_event_quarantine') IS NOT NULL THEN
        SELECT string_agg(tx_hash || ':' || log_index::text, ', ' ORDER BY id)
        INTO bad
        FROM blk.chain_event_quarantine
        WHERE resolved_at IS NULL;

        IF bad IS NOT NULL THEN
            RAISE EXCEPTION
                '000032 down refused: blk.chain_event_quarantine holds unresolved event(s) [%]. '
                'Reconcile or archive them before rolling back.',
                bad;
        END IF;
    END IF;
END $$;

DROP TABLE IF EXISTS blk.escrow_surplus_refunds;
DROP TABLE IF EXISTS blk.chain_event_quarantine;
DROP TABLE IF EXISTS blk.chain_cursor;
DROP TABLE IF EXISTS blk.wallet_challenge;

DROP INDEX IF EXISTS iss.issuance_orders_refund_tx_hash_idx;
DROP INDEX IF EXISTS iss.issuance_orders_refund_tx_hash_uidx;
ALTER TABLE iss.issuance_orders DROP CONSTRAINT IF EXISTS issuance_orders_refund_tx_hash_ck;
ALTER TABLE iss.issuance_orders DROP COLUMN IF EXISTS refund_tx_hash;
ALTER TABLE iss.issuance_orders DROP CONSTRAINT IF EXISTS issuance_orders_delivery_tx_nonce_ck;
ALTER TABLE iss.issuance_orders DROP COLUMN IF EXISTS delivery_tx_nonce;
ALTER TABLE iss.issuance_orders DROP COLUMN IF EXISTS delivery_raw_tx;
ALTER TABLE iss.issuance_orders DROP CONSTRAINT IF EXISTS issuance_orders_reversal_tx_nonce_ck;
ALTER TABLE iss.issuance_orders DROP COLUMN IF EXISTS reversal_tx_nonce;
ALTER TABLE iss.issuance_orders DROP COLUMN IF EXISTS reversal_raw_tx;

DROP INDEX IF EXISTS iss.issuance_order_payments_tx_hash_uidx;
ALTER TABLE iss.issuance_order_payments DROP CONSTRAINT IF EXISTS issuance_order_payments_log_index_ck;
ALTER TABLE iss.issuance_order_payments DROP COLUMN IF EXISTS log_index;
CREATE UNIQUE INDEX IF NOT EXISTS issuance_order_payments_tx_hash_uidx
    ON iss.issuance_order_payments (tx_hash) WHERE tx_hash IS NOT NULL;

ALTER TABLE iss.issuance_orders DROP CONSTRAINT IF EXISTS issuance_orders_payout_wallet_ck;
ALTER TABLE iss.issuance_orders DROP COLUMN IF EXISTS payout_wallet_address;

ALTER TABLE ass.real_estate_shares_config DROP CONSTRAINT IF EXISTS real_estate_shares_config_payout_wallet_ck;
ALTER TABLE ass.real_estate_shares_config DROP COLUMN IF EXISTS payout_wallet_address;

ALTER TABLE ass.issuer DROP CONSTRAINT IF EXISTS issuer_wallet_address_ck;
ALTER TABLE ass.issuer DROP COLUMN IF EXISTS wallet_address;
