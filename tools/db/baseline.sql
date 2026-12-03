SET search_path = '';
CREATE SCHEMA IF NOT EXISTS ass;
CREATE SCHEMA IF NOT EXISTS blk;
CREATE SCHEMA IF NOT EXISTS iss;
CREATE SCHEMA IF NOT EXISTS rel;
CREATE SCHEMA IF NOT EXISTS usr;
CREATE OR REPLACE FUNCTION ass.real_estate_sync_active()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
DECLARE projected BOOLEAN;
BEGIN
SELECT s.is_public INTO projected
FROM ass.real_estate_status s
WHERE s.id = NEW.status_id;
-- A foreign key already rejects an unknown status, but it is checked after
-- this trigger has run. Raising here turns a constraint violation into a
-- sentence, and keeps the projection honest if that key is ever dropped.
IF NOT FOUND THEN RAISE EXCEPTION 'unknown ass.real_estate_status id: %',
NEW.status_id;
END IF;
NEW.active := projected;
RETURN NEW;
END;
$function$
;
CREATE OR REPLACE FUNCTION ass.real_estate_sync_contract_address()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$ BEGIN IF NEW.token_id IS NULL THEN NEW.contract_address := NULL;
ELSE
SELECT t.address INTO NEW.contract_address
FROM blk.token t
WHERE t.id = NEW.token_id;
END IF;
RETURN NEW;
END;
$function$
;
CREATE OR REPLACE FUNCTION blk.update_updated_at_column()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$ BEGIN NEW.updated_at = NOW();
RETURN NEW;
END;
$function$
;
CREATE OR REPLACE FUNCTION iss.issuance_order_status_history_append_only()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
    RAISE EXCEPTION
        'iss.issuance_order_status_history is append-only: % is refused. Correct an order by recording the transition that corrects it.',
        TG_OP;
END;
$function$
;
CREATE OR REPLACE FUNCTION usr.kyc_verification_sync_user()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
DECLARE
    target_user     integer;
    latest_status   text;
    latest_expires  timestamptz;
    latest_country  text;
BEGIN
    -- On DELETE, OLD carries the user; on INSERT and UPDATE, NEW does.
    target_user := COALESCE(NEW.user_id, OLD.user_id);

    SELECT status, expires_at, declared_country_code
    INTO latest_status, latest_expires, latest_country
    FROM usr.kyc_verification
    WHERE user_id = target_user
    ORDER BY submitted_at DESC, id DESC
    LIMIT 1;

    IF NOT FOUND THEN
        -- Every verification of this user is gone: the profile goes back to
        -- never having submitted anything, rather than keeping a state no row
        -- supports any more.
        UPDATE usr.users
        SET kyc_status     = 'none',
            kyc_expires_at = NULL,
            country_code   = NULL,
            updated_at     = now()
        WHERE id = target_user;
        RETURN NULL;
    END IF;

    UPDATE usr.users
    SET kyc_status = CASE latest_status
                         WHEN 'submitted' THEN 'pending'
                         WHEN 'approved'  THEN 'approved'
                         WHEN 'rejected'  THEN 'rejected'
                         WHEN 'revoked'   THEN 'revoked'
                     END,
        -- Only an approval carries an expiry and a country. Projecting them
        -- from a rejected or revoked row would leave a valid-looking date next
        -- to a status that grants nothing.
        kyc_expires_at = CASE WHEN latest_status = 'approved' THEN latest_expires ELSE NULL END,
        country_code   = CASE WHEN latest_status = 'approved' THEN latest_country ELSE country_code END,
        updated_at     = now()
    WHERE id = target_user;

    -- kyc_verified_at is deliberately untouched: it dates the on-chain
    -- confirmation, not the decision (D13). The existing CHECK
    -- (kyc_status <> 'verified' OR kyc_verified_at IS NOT NULL) therefore stays
    -- satisfied, because M2-4 writes both in a single UPDATE.

    RETURN NULL;
END;
$function$
;
CREATE SEQUENCE IF NOT EXISTS ass.issuer_id_seq AS integer INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START WITH 1 NO CYCLE;
CREATE SEQUENCE IF NOT EXISTS ass.real_estate_media_id_seq AS integer INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START WITH 1 NO CYCLE;
CREATE SEQUENCE IF NOT EXISTS blk.contract_id_seq AS bigint INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 NO CYCLE;
CREATE SEQUENCE IF NOT EXISTS blk.contract_implementation_id_seq AS bigint INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 NO CYCLE;
CREATE SEQUENCE IF NOT EXISTS blk.token_id_seq AS integer INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START WITH 1 NO CYCLE;
CREATE SEQUENCE IF NOT EXISTS blk.token_transaction_id_seq AS integer INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START WITH 1 NO CYCLE;
CREATE SEQUENCE IF NOT EXISTS iss.issuance_order_statuses_id_seq AS integer INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START WITH 1 NO CYCLE;
CREATE SEQUENCE IF NOT EXISTS iss.issuance_orders_id_seq AS bigint INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 NO CYCLE;
CREATE SEQUENCE IF NOT EXISTS rel.user_asset_favorite_id_seq AS bigint INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 NO CYCLE;
CREATE SEQUENCE IF NOT EXISTS usr.users_id_seq AS integer INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START WITH 1 NO CYCLE;
CREATE TABLE IF NOT EXISTS ass.issuer (
    id integer DEFAULT nextval('ass.issuer_id_seq'::regclass) NOT NULL,
    name text NOT NULL,
    legal_form text NOT NULL,
    registration_number text,
    country_code character(2) DEFAULT 'LU'::bpchar NOT NULL,
    lei_code character(20),
    status_id smallint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    wallet_address character varying(42)
);
CREATE TABLE IF NOT EXISTS ass.issuer_status (
    id smallint NOT NULL,
    code text NOT NULL,
    label text NOT NULL,
    is_final boolean DEFAULT false NOT NULL
);
CREATE TABLE IF NOT EXISTS ass.payment_frequency_type (
    id integer GENERATED BY DEFAULT AS IDENTITY NOT NULL,
    name character varying(50) NOT NULL
);
CREATE TABLE IF NOT EXISTS ass.real_estate (
    id integer GENERATED BY DEFAULT AS IDENTITY NOT NULL,
    title character varying(255) NOT NULL,
    description character varying(2000),
    imageurl character varying(500),
    estate_type integer NOT NULL,
    active boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    contract_address character varying(42),
    status_id smallint DEFAULT 1 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    published_at timestamp with time zone,
    issuer_id integer NOT NULL,
    token_id integer,
    deleted_at timestamp with time zone
);
CREATE TABLE IF NOT EXISTS ass.real_estate_address (
    real_estate_id integer NOT NULL,
    street text NOT NULL,
    street_complement text,
    postal_code text NOT NULL,
    city text NOT NULL,
    region text,
    country_code character(2) NOT NULL,
    latitude numeric(9,6),
    longitude numeric(9,6),
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS ass.real_estate_media (
    id integer DEFAULT nextval('ass.real_estate_media_id_seq'::regclass) NOT NULL,
    real_estate_id integer NOT NULL,
    url text NOT NULL,
    alt_text text,
    media_type text DEFAULT 'image'::text NOT NULL,
    "position" integer DEFAULT 0 NOT NULL,
    is_cover boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS ass.real_estate_shares_config (
    id integer GENERATED BY DEFAULT AS IDENTITY NOT NULL,
    real_estate_id integer NOT NULL,
    total_shares numeric(20,0) NOT NULL,
    price_per_share numeric(20,8) NOT NULL,
    yield numeric(7,4),
    payment_frequency integer,
    payment_frequency_type integer,
    currency_code character(3) DEFAULT 'EUR'::bpchar NOT NULL,
    compartment_ref text,
    min_investment numeric(20,8),
    max_investment numeric(20,8),
    entry_fee_rate numeric(7,4),
    mgmt_fee_rate numeric(7,4),
    exit_fee_rate numeric(7,4),
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    total_valuation numeric(40,8) GENERATED ALWAYS AS ((total_shares * price_per_share)) STORED,
    max_shares_per_investor numeric(20,0),
    payout_wallet_address character varying(42)
);
CREATE TABLE IF NOT EXISTS ass.real_estate_specification (
    id integer GENERATED BY DEFAULT AS IDENTITY NOT NULL,
    real_estate_id integer NOT NULL,
    lot_size numeric(12,2),
    surface_area numeric(12,2) NOT NULL,
    bedroom_number integer,
    bathroom_number integer,
    pool_size numeric(12,2),
    terrace_size numeric(12,2),
    built_year integer,
    energy_class character(1),
    ges_class character(1)
);
CREATE TABLE IF NOT EXISTS ass.real_estate_status (
    id smallint NOT NULL,
    code text NOT NULL,
    label text NOT NULL,
    is_final boolean DEFAULT false NOT NULL,
    is_public boolean DEFAULT false NOT NULL,
    "position" smallint DEFAULT 0 NOT NULL
);
CREATE TABLE IF NOT EXISTS ass.real_estate_type (
    id integer GENERATED BY DEFAULT AS IDENTITY NOT NULL,
    name character varying(50) NOT NULL,
    active boolean DEFAULT true NOT NULL
);
CREATE TABLE IF NOT EXISTS blk.chain_cursor (
    cursor_name text NOT NULL,
    chain_id bigint NOT NULL,
    contract_address character varying(42) NOT NULL,
    last_block bigint NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS blk.chain_event_quarantine (
    id bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    cursor_name text NOT NULL,
    chain_id bigint NOT NULL,
    contract_address character varying(42) NOT NULL,
    block_number bigint NOT NULL,
    block_hash character varying(66) NOT NULL,
    tx_hash character varying(66) NOT NULL,
    log_index integer NOT NULL,
    order_key_hex character varying(66),
    topics text[] NOT NULL,
    data_hex text NOT NULL,
    last_error text NOT NULL,
    attempts integer DEFAULT 1 NOT NULL,
    resolved_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS blk.chains (
    id bigint NOT NULL,
    name text NOT NULL,
    network text NOT NULL,
    is_evm boolean DEFAULT true NOT NULL,
    rpc_url text,
    explorer_url text,
    native_symbol text NOT NULL,
    created_at timestamp without time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS blk.contract_implementation (
    id bigint DEFAULT nextval('blk.contract_implementation_id_seq'::regclass) NOT NULL,
    tx_hash character varying(66) NOT NULL,
    address character varying(42) NOT NULL,
    contract_name character varying(50) NOT NULL,
    created_at timestamp with time zone DEFAULT now(),
    version smallint,
    chain_id bigint
);
CREATE TABLE IF NOT EXISTS blk.contract_instance (
    id bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    contract_implementation_id bigint NOT NULL,
    parent_contract_id bigint NOT NULL,
    address character varying(42) NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    contract_name character varying(50),
    chain_id bigint
);
CREATE TABLE IF NOT EXISTS blk.contract_role (
    id bigint DEFAULT nextval('blk.contract_id_seq'::regclass) NOT NULL,
    tx_hash character varying(66) NOT NULL,
    address character varying(42) NOT NULL,
    contract_name character varying(50) NOT NULL,
    created_at timestamp with time zone DEFAULT now()
);
CREATE TABLE IF NOT EXISTS blk.escrow_surplus_refunds (
    id bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    order_id bigint NOT NULL,
    order_reference character varying(64) NOT NULL,
    deposit_tx_hash character varying(66) NOT NULL,
    deposit_log_index integer,
    refund_tx_hash character varying(66),
    status character varying(20) DEFAULT 'PENDING'::character varying NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS blk.eth_transaction (
    id bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    tx_hash character varying(66) NOT NULL,
    tx_name character varying(50) NOT NULL,
    block_number bigint NOT NULL,
    to_address character varying(42),
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    value_wei numeric(78,0) NOT NULL
);
CREATE TABLE IF NOT EXISTS blk.identity (
    id bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    user_id bigint NOT NULL,
    wallet_id bigint NOT NULL,
    address character varying(42) NOT NULL,
    tx_hash character varying(66) NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS blk.token (
    id integer DEFAULT nextval('blk.token_id_seq'::regclass) NOT NULL,
    symbol character varying(50) NOT NULL,
    token_name character varying(100) NOT NULL,
    address character varying(42) NOT NULL,
    nb_decimal bigint NOT NULL,
    modular_compliance_addr character varying(42),
    created_at timestamp without time zone DEFAULT now() NOT NULL,
    salt text
);
CREATE TABLE IF NOT EXISTS blk.token_transaction (
    id integer DEFAULT nextval('blk.token_transaction_id_seq'::regclass) NOT NULL,
    token_id integer NOT NULL,
    tx_hash character varying(66) NOT NULL,
    tx_name character varying(100) NOT NULL,
    created_at timestamp without time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS blk.user_wallet (
    id bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    user_id bigint NOT NULL,
    wallet_address character varying(42) NOT NULL,
    label character varying(50),
    is_active boolean DEFAULT true NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    custody text DEFAULT 'custodial'::text NOT NULL
);
CREATE TABLE IF NOT EXISTS blk.wallet_challenge (
    id bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    user_id bigint NOT NULL,
    wallet_address character varying(42) NOT NULL,
    nonce character varying(66) NOT NULL,
    message text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    reserved_at timestamp with time zone,
    onchain_started boolean DEFAULT false NOT NULL,
    source_wallet_address character varying(42),
    consumed_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS iss.issuance_order_fees (
    id bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    order_id bigint NOT NULL,
    fee_code text NOT NULL,
    rate numeric(7,4) NOT NULL,
    base_amount numeric(20,2) NOT NULL,
    amount numeric(20,2) NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS iss.issuance_order_payments (
    id bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    order_id bigint NOT NULL,
    kind text NOT NULL,
    provider text NOT NULL,
    amount numeric(20,2) NOT NULL,
    currency_code character(3) NOT NULL,
    external_reference text,
    recorded_by_user_id bigint,
    idempotency_key text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    tx_hash character varying(66),
    log_index integer
);
CREATE TABLE IF NOT EXISTS iss.issuance_order_status_history (
    id bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    order_id bigint NOT NULL,
    from_status_id integer,
    to_status_id integer NOT NULL,
    actor_user_id bigint,
    reason text,
    tx_hash character varying(66),
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS iss.issuance_order_statuses (
    id integer DEFAULT nextval('iss.issuance_order_statuses_id_seq'::regclass) NOT NULL,
    code character varying(30) NOT NULL,
    label character varying(100) NOT NULL,
    is_final boolean DEFAULT false NOT NULL,
    counts_as_reserved boolean DEFAULT true NOT NULL
);
CREATE TABLE IF NOT EXISTS iss.issuance_orders (
    id bigint DEFAULT nextval('iss.issuance_orders_id_seq'::regclass) NOT NULL,
    user_id bigint NOT NULL,
    asset_id bigint NOT NULL,
    quantity integer NOT NULL,
    status_id integer NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    order_reference character varying(32),
    delivery_tx_hash character varying(66),
    reversal_tx_hash character varying(66),
    unit_price numeric(20,8),
    currency_code character(3),
    gross_amount numeric(20,2),
    fee_amount numeric(20,2),
    amount_due numeric(20,2),
    reservation_expires_at timestamp with time zone,
    idempotency_key text,
    refund_reason text,
    payout_wallet_address character varying(42),
    refund_tx_hash character varying(66),
    delivery_tx_nonce bigint,
    delivery_raw_tx bytea,
    reversal_tx_nonce bigint,
    reversal_raw_tx bytea
);
CREATE TABLE IF NOT EXISTS rel.user_asset_favorite (
    id bigint DEFAULT nextval('rel.user_asset_favorite_id_seq'::regclass) NOT NULL,
    user_id bigint NOT NULL,
    real_estate_id bigint NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS usr.kyc_verification (
    id bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    user_id integer NOT NULL,
    status text NOT NULL,
    declared_full_name text,
    declared_country_code text,
    submitted_at timestamp with time zone DEFAULT now() NOT NULL,
    decided_at timestamp with time zone,
    decided_by integer,
    rejection_reason text,
    expires_at timestamp with time zone,
    revoked_at timestamp with time zone,
    revoked_by integer,
    revocation_reason text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS usr.users (
    id integer DEFAULT nextval('usr.users_id_seq'::regclass) NOT NULL,
    full_name character varying(255) NOT NULL,
    email character varying(255) NOT NULL,
    password character varying(255) NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    last_connexion timestamp with time zone,
    role text DEFAULT 'USER'::text NOT NULL,
    kyc_status text DEFAULT 'none'::text NOT NULL,
    kyc_verified_at timestamp with time zone,
    kyc_expires_at timestamp with time zone,
    country_code text
);
ALTER TABLE ass.issuer ADD CONSTRAINT issuer_country_code_ck CHECK ((country_code ~ '^[A-Z]{2}$'::text));
ALTER TABLE ass.issuer ADD CONSTRAINT issuer_lei_ck CHECK (((lei_code IS NULL) OR (lei_code ~ '^[A-Z0-9]{20}$'::text)));
ALTER TABLE ass.issuer ADD CONSTRAINT issuer_pkey PRIMARY KEY (id);
ALTER TABLE ass.issuer ADD CONSTRAINT issuer_wallet_address_ck CHECK (((wallet_address IS NULL) OR ((wallet_address)::text ~ '^0x[0-9a-fA-F]{40}$'::text)));
ALTER TABLE ass.issuer_status ADD CONSTRAINT issuer_status_code_key UNIQUE (code);
ALTER TABLE ass.issuer_status ADD CONSTRAINT issuer_status_pkey PRIMARY KEY (id);
ALTER TABLE ass.payment_frequency_type ADD CONSTRAINT pk_payment_frequency_type PRIMARY KEY (id);
ALTER TABLE ass.real_estate ADD CONSTRAINT pk_real_estates PRIMARY KEY (id);
ALTER TABLE ass.real_estate ADD CONSTRAINT real_estate_active_requires_token_ck CHECK (((NOT active) OR (token_id IS NOT NULL)));
ALTER TABLE ass.real_estate ADD CONSTRAINT real_estate_deleted_not_tokenized_ck CHECK (((deleted_at IS NULL) OR (token_id IS NULL)));
ALTER TABLE ass.real_estate ADD CONSTRAINT real_estate_deleted_status_ck CHECK (((deleted_at IS NULL) OR (status_id = 7)));
ALTER TABLE ass.real_estate_address ADD CONSTRAINT real_estate_address_coordinates_ck CHECK (((latitude IS NULL) = (longitude IS NULL)));
ALTER TABLE ass.real_estate_address ADD CONSTRAINT real_estate_address_country_code_ck CHECK ((country_code ~ '^[A-Z]{2}$'::text));
ALTER TABLE ass.real_estate_address ADD CONSTRAINT real_estate_address_latitude_ck CHECK (((latitude IS NULL) OR ((latitude >= ('-90'::integer)::numeric) AND (latitude <= (90)::numeric))));
ALTER TABLE ass.real_estate_address ADD CONSTRAINT real_estate_address_longitude_ck CHECK (((longitude IS NULL) OR ((longitude >= ('-180'::integer)::numeric) AND (longitude <= (180)::numeric))));
ALTER TABLE ass.real_estate_address ADD CONSTRAINT real_estate_address_pkey PRIMARY KEY (real_estate_id);
ALTER TABLE ass.real_estate_media ADD CONSTRAINT real_estate_media_pkey PRIMARY KEY (id);
ALTER TABLE ass.real_estate_media ADD CONSTRAINT real_estate_media_position_ck CHECK (("position" >= 0));
ALTER TABLE ass.real_estate_media ADD CONSTRAINT real_estate_media_type_ck CHECK ((media_type = ANY (ARRAY['image'::text, 'video'::text, 'floorplan'::text, 'virtual_tour'::text])));
ALTER TABLE ass.real_estate_shares_config ADD CONSTRAINT pk_real_estate_shares_config PRIMARY KEY (id);
ALTER TABLE ass.real_estate_shares_config ADD CONSTRAINT real_estate_shares_config_currency_ck CHECK ((currency_code ~ '^[A-Z]{3}$'::text));
ALTER TABLE ass.real_estate_shares_config ADD CONSTRAINT real_estate_shares_config_fees_ck CHECK ((((entry_fee_rate IS NULL) OR ((entry_fee_rate >= (0)::numeric) AND (entry_fee_rate <= (100)::numeric))) AND ((mgmt_fee_rate IS NULL) OR ((mgmt_fee_rate >= (0)::numeric) AND (mgmt_fee_rate <= (100)::numeric))) AND ((exit_fee_rate IS NULL) OR ((exit_fee_rate >= (0)::numeric) AND (exit_fee_rate <= (100)::numeric)))));
ALTER TABLE ass.real_estate_shares_config ADD CONSTRAINT real_estate_shares_config_investment_range_ck CHECK (((min_investment IS NULL) OR (max_investment IS NULL) OR (min_investment <= max_investment)));
ALTER TABLE ass.real_estate_shares_config ADD CONSTRAINT real_estate_shares_config_max_shares_ck CHECK (((max_shares_per_investor IS NULL) OR ((max_shares_per_investor > (0)::numeric) AND (max_shares_per_investor <= total_shares))));
ALTER TABLE ass.real_estate_shares_config ADD CONSTRAINT real_estate_shares_config_payout_wallet_ck CHECK (((payout_wallet_address IS NULL) OR ((payout_wallet_address)::text ~ '^0x[0-9a-fA-F]{40}$'::text)));
ALTER TABLE ass.real_estate_shares_config ADD CONSTRAINT real_estate_shares_config_price_per_share_ck CHECK (((price_per_share IS NULL) OR (price_per_share >= (0)::numeric)));
ALTER TABLE ass.real_estate_shares_config ADD CONSTRAINT real_estate_shares_config_total_shares_ck CHECK (((total_shares IS NULL) OR (total_shares > (0)::numeric)));
ALTER TABLE ass.real_estate_specification ADD CONSTRAINT pk_real_estate_specifications PRIMARY KEY (id);
ALTER TABLE ass.real_estate_specification ADD CONSTRAINT real_estate_specification_built_year_ck CHECK (((built_year IS NULL) OR ((built_year >= 1000) AND (built_year <= 2200))));
ALTER TABLE ass.real_estate_specification ADD CONSTRAINT real_estate_specification_energy_class_ck CHECK (((energy_class IS NULL) OR ((energy_class >= 'A'::bpchar) AND (energy_class <= 'G'::bpchar))));
ALTER TABLE ass.real_estate_specification ADD CONSTRAINT real_estate_specification_ges_class_ck CHECK (((ges_class IS NULL) OR ((ges_class >= 'A'::bpchar) AND (ges_class <= 'G'::bpchar))));
ALTER TABLE ass.real_estate_specification ADD CONSTRAINT real_estate_specification_measures_ck CHECK ((((lot_size IS NULL) OR (lot_size >= (0)::numeric)) AND ((surface_area IS NULL) OR (surface_area >= (0)::numeric)) AND ((pool_size IS NULL) OR (pool_size >= (0)::numeric)) AND ((terrace_size IS NULL) OR (terrace_size >= (0)::numeric))));
ALTER TABLE ass.real_estate_status ADD CONSTRAINT real_estate_status_code_key UNIQUE (code);
ALTER TABLE ass.real_estate_status ADD CONSTRAINT real_estate_status_pkey PRIMARY KEY (id);
ALTER TABLE ass.real_estate_type ADD CONSTRAINT pk_estate_type PRIMARY KEY (id);
ALTER TABLE blk.chain_cursor ADD CONSTRAINT chain_cursor_chain_id_ck CHECK ((chain_id > 0));
ALTER TABLE blk.chain_cursor ADD CONSTRAINT chain_cursor_contract_address_ck CHECK (((contract_address)::text ~ '^0x[0-9a-fA-F]{40}$'::text));
ALTER TABLE blk.chain_cursor ADD CONSTRAINT chain_cursor_last_block_ck CHECK ((last_block >= 0));
ALTER TABLE blk.chain_cursor ADD CONSTRAINT chain_cursor_name_ck CHECK ((length(btrim(cursor_name)) > 0));
ALTER TABLE blk.chain_cursor ADD CONSTRAINT chain_cursor_pkey PRIMARY KEY (cursor_name);
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_block_ck CHECK (((block_number >= 0) AND (log_index >= 0) AND (attempts >= 1)));
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_block_hash_ck CHECK (((block_hash)::text ~ '^0x[0-9a-fA-F]{64}$'::text));
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_chain_id_ck CHECK ((chain_id > 0));
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_contract_address_ck CHECK (((contract_address)::text ~ '^0x[0-9a-fA-F]{40}$'::text));
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_event_uk UNIQUE (chain_id, block_hash, tx_hash, log_index);
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_order_key_ck CHECK (((order_key_hex IS NULL) OR ((order_key_hex)::text ~ '^0x[0-9a-fA-F]{64}$'::text)));
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_pkey PRIMARY KEY (id);
ALTER TABLE blk.chain_event_quarantine ADD CONSTRAINT chain_event_quarantine_tx_hash_ck CHECK (((tx_hash)::text ~ '^0x[0-9a-fA-F]{64}$'::text));
ALTER TABLE blk.chains ADD CONSTRAINT chains_pkey PRIMARY KEY (id);
ALTER TABLE blk.contract_implementation ADD CONSTRAINT contract_implementation_address_check CHECK (((address)::text ~ '^0x[a-fA-F0-9]{40}$'::text));
ALTER TABLE blk.contract_implementation ADD CONSTRAINT contract_implementation_address_key UNIQUE (address);
ALTER TABLE blk.contract_implementation ADD CONSTRAINT contract_implementation_contract_name_key UNIQUE (contract_name);
ALTER TABLE blk.contract_implementation ADD CONSTRAINT contract_implementation_pkey PRIMARY KEY (id);
ALTER TABLE blk.contract_implementation ADD CONSTRAINT contract_implementation_tx_hash_check CHECK (((tx_hash)::text ~ '^0x[a-fA-F0-9]{64}$'::text));
ALTER TABLE blk.contract_implementation ADD CONSTRAINT contract_implementation_tx_hash_key UNIQUE (tx_hash);
ALTER TABLE blk.contract_instance ADD CONSTRAINT contract_instance_address_unique UNIQUE (address);
ALTER TABLE blk.contract_instance ADD CONSTRAINT contract_instance_pkey PRIMARY KEY (id);
ALTER TABLE blk.contract_role ADD CONSTRAINT contract_address_check CHECK (((address)::text ~ '^0x[0-9a-fA-F]{40}$'::text));
ALTER TABLE blk.contract_role ADD CONSTRAINT contract_pkey PRIMARY KEY (id);
ALTER TABLE blk.contract_role ADD CONSTRAINT contract_role_contract_name_key UNIQUE (contract_name);
ALTER TABLE blk.contract_role ADD CONSTRAINT contract_tx_hash_check CHECK (((tx_hash)::text ~ '^0x[0-9a-fA-F]{64}$'::text));
ALTER TABLE blk.escrow_surplus_refunds ADD CONSTRAINT escrow_surplus_refunds_deposit_tx_ck CHECK (((deposit_tx_hash)::text ~ '^0x[0-9a-fA-F]{64}$'::text));
ALTER TABLE blk.escrow_surplus_refunds ADD CONSTRAINT escrow_surplus_refunds_log_index_ck CHECK (((deposit_log_index IS NULL) OR (deposit_log_index >= 0)));
ALTER TABLE blk.escrow_surplus_refunds ADD CONSTRAINT escrow_surplus_refunds_pkey PRIMARY KEY (id);
ALTER TABLE blk.escrow_surplus_refunds ADD CONSTRAINT escrow_surplus_refunds_refund_tx_ck CHECK (((refund_tx_hash IS NULL) OR ((refund_tx_hash)::text ~ '^0x[0-9a-fA-F]{64}$'::text)));
ALTER TABLE blk.escrow_surplus_refunds ADD CONSTRAINT escrow_surplus_refunds_status_ck CHECK (((status)::text = ANY (ARRAY[('PENDING'::character varying)::text, ('REFUNDED'::character varying)::text])));
ALTER TABLE blk.eth_transaction ADD CONSTRAINT eth_transaction_pkey PRIMARY KEY (id);
ALTER TABLE blk.eth_transaction ADD CONSTRAINT eth_transaction_tx_hash_unique UNIQUE (tx_hash);
ALTER TABLE blk.identity ADD CONSTRAINT identity_address_unique UNIQUE (address);
ALTER TABLE blk.identity ADD CONSTRAINT identity_pkey PRIMARY KEY (id);
ALTER TABLE blk.identity ADD CONSTRAINT identity_tx_hash_unique UNIQUE (tx_hash);
ALTER TABLE blk.token ADD CONSTRAINT modular_compliance_addr_check CHECK (((modular_compliance_addr IS NULL) OR ((modular_compliance_addr)::text ~ '^0x[a-fA-F0-9]{40}$'::text)));
ALTER TABLE blk.token ADD CONSTRAINT token_addr_check CHECK (((address)::text ~ '^0x[a-fA-F0-9]{40}$'::text));
ALTER TABLE blk.token ADD CONSTRAINT token_name_unique UNIQUE (token_name);
ALTER TABLE blk.token ADD CONSTRAINT token_nb_decimal_ck CHECK (((nb_decimal >= 0) AND (nb_decimal <= 18))) NOT VALID;
ALTER TABLE blk.token ADD CONSTRAINT token_pkey PRIMARY KEY (id);
ALTER TABLE blk.token ADD CONSTRAINT token_salt_not_empty_ck CHECK (((salt IS NULL) OR (salt <> ''::text)));
ALTER TABLE blk.token_transaction ADD CONSTRAINT token_transaction_pkey PRIMARY KEY (id);
ALTER TABLE blk.token_transaction ADD CONSTRAINT tx_hash_check CHECK (((tx_hash)::text ~ '^0x[a-fA-F0-9]{64}$'::text));
ALTER TABLE blk.user_wallet ADD CONSTRAINT user_wallet_custody_ck CHECK ((custody = ANY (ARRAY['custodial'::text, 'external'::text])));
ALTER TABLE blk.user_wallet ADD CONSTRAINT user_wallet_pkey PRIMARY KEY (id);
ALTER TABLE blk.user_wallet ADD CONSTRAINT user_wallet_wallet_address_key UNIQUE (wallet_address);
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_address_ck CHECK (((wallet_address)::text ~ '^0x[0-9a-fA-F]{40}$'::text));
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_expiry_ck CHECK ((expires_at > created_at));
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_nonce_ck CHECK (((nonce)::text ~ '^0x[0-9a-fA-F]{64}$'::text));
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_nonce_uk UNIQUE (nonce);
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_pkey PRIMARY KEY (id);
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_source_address_ck CHECK (((source_wallet_address IS NULL) OR ((source_wallet_address)::text ~ '^0x[0-9a-fA-F]{40}$'::text)));
ALTER TABLE iss.issuance_order_fees ADD CONSTRAINT issuance_order_fees_amount_ck CHECK (((rate >= (0)::numeric) AND (rate <= (100)::numeric) AND (base_amount >= (0)::numeric) AND (amount = round(((base_amount * rate) / (100)::numeric), 2))));
ALTER TABLE iss.issuance_order_fees ADD CONSTRAINT issuance_order_fees_code_ck CHECK ((fee_code = 'ENTRY'::text));
ALTER TABLE iss.issuance_order_fees ADD CONSTRAINT issuance_order_fees_pkey PRIMARY KEY (id);
ALTER TABLE iss.issuance_order_payments ADD CONSTRAINT issuance_order_payments_amount_ck CHECK ((amount > (0)::numeric));
ALTER TABLE iss.issuance_order_payments ADD CONSTRAINT issuance_order_payments_kind_ck CHECK ((kind = ANY (ARRAY['PAYMENT'::text, 'REFUND'::text])));
ALTER TABLE iss.issuance_order_payments ADD CONSTRAINT issuance_order_payments_log_index_ck CHECK (((log_index IS NULL) OR ((provider = 'ONCHAIN'::text) AND (log_index >= 0))));
ALTER TABLE iss.issuance_order_payments ADD CONSTRAINT issuance_order_payments_mode_ck CHECK ((((provider <> 'MANUAL'::text) OR ((tx_hash IS NULL) AND (recorded_by_user_id IS NOT NULL))) AND ((provider <> 'ONCHAIN'::text) OR ((tx_hash IS NOT NULL) AND (recorded_by_user_id IS NULL)))));
ALTER TABLE iss.issuance_order_payments ADD CONSTRAINT issuance_order_payments_pkey PRIMARY KEY (id);
ALTER TABLE iss.issuance_order_payments ADD CONSTRAINT issuance_order_payments_provider_ck CHECK ((provider = ANY (ARRAY['MANUAL'::text, 'ONCHAIN'::text])));
ALTER TABLE iss.issuance_order_payments ADD CONSTRAINT issuance_order_payments_tx_hash_ck CHECK (((tx_hash IS NULL) OR ((tx_hash)::text ~ '^0x[0-9a-fA-F]{64}$'::text)));
ALTER TABLE iss.issuance_order_status_history ADD CONSTRAINT issuance_order_status_history_pkey PRIMARY KEY (id);
ALTER TABLE iss.issuance_order_status_history ADD CONSTRAINT issuance_order_status_history_transition_ck CHECK (((from_status_id IS NULL) OR (from_status_id <> to_status_id)));
ALTER TABLE iss.issuance_order_status_history ADD CONSTRAINT issuance_order_status_history_tx_hash_ck CHECK (((tx_hash IS NULL) OR ((tx_hash)::text ~ '^0x[0-9a-fA-F]{64}$'::text)));
ALTER TABLE iss.issuance_order_statuses ADD CONSTRAINT issuance_order_statuses_code_key UNIQUE (code);
ALTER TABLE iss.issuance_order_statuses ADD CONSTRAINT issuance_order_statuses_pkey PRIMARY KEY (id);
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_amounts_ck CHECK (((num_nonnulls(unit_price, currency_code, gross_amount, fee_amount, amount_due) = ANY (ARRAY[0, 5])) AND ((unit_price IS NULL) OR ((gross_amount = round(((quantity)::numeric * unit_price), 2)) AND (fee_amount >= (0)::numeric) AND (amount_due = (gross_amount + fee_amount))))));
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_awaiting_payment_ck CHECK (((status_id <> 2) OR ((reservation_expires_at IS NOT NULL) AND (reservation_expires_at > created_at) AND (amount_due IS NOT NULL))));
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_delivered_hash_ck CHECK (((status_id <> ALL (ARRAY[5, 10, 11, 12])) OR (delivery_tx_hash IS NOT NULL)));
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_delivery_tx_hash_ck CHECK (((delivery_tx_hash IS NULL) OR ((delivery_tx_hash)::text ~ '^0x[0-9a-fA-F]{64}$'::text)));
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_delivery_tx_nonce_ck CHECK (((delivery_tx_nonce IS NULL) OR (delivery_tx_nonce >= 0)));
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_order_reference_uk UNIQUE (order_reference);
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_payout_wallet_ck CHECK (((payout_wallet_address IS NULL) OR ((payout_wallet_address)::text ~ '^0x[0-9a-fA-F]{40}$'::text)));
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_pkey PRIMARY KEY (id);
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_quantity_check CHECK ((quantity > 0));
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_refund_has_reason_ck CHECK (((status_id <> ALL (ARRAY[13, 14])) OR (refund_reason IS NOT NULL)));
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_refund_reason_ck CHECK (((refund_reason IS NULL) OR (refund_reason = ANY (ARRAY['PLATFORM'::text, 'INVESTOR_REQUEST'::text]))));
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_refund_tx_hash_ck CHECK (((refund_tx_hash IS NULL) OR ((refund_tx_hash)::text ~ '^0x[0-9a-fA-F]{64}$'::text)));
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_reversal_tx_hash_ck CHECK (((reversal_tx_hash IS NULL) OR ((reversal_tx_hash)::text ~ '^0x[0-9a-fA-F]{64}$'::text)));
ALTER TABLE iss.issuance_orders ADD CONSTRAINT issuance_orders_reversal_tx_nonce_ck CHECK (((reversal_tx_nonce IS NULL) OR (reversal_tx_nonce >= 0)));
ALTER TABLE rel.user_asset_favorite ADD CONSTRAINT uq_user_asset_favorite UNIQUE (user_id, real_estate_id);
ALTER TABLE rel.user_asset_favorite ADD CONSTRAINT user_asset_favorite_pkey PRIMARY KEY (id);
ALTER TABLE usr.kyc_verification ADD CONSTRAINT kyc_verification_approved_country_ck CHECK (((status <> 'approved'::text) OR (declared_country_code IS NOT NULL)));
ALTER TABLE usr.kyc_verification ADD CONSTRAINT kyc_verification_country_code_ck CHECK (((declared_country_code IS NULL) OR (declared_country_code ~ '^[A-Z]{2}$'::text)));
ALTER TABLE usr.kyc_verification ADD CONSTRAINT kyc_verification_decided_ck CHECK (((status = 'submitted'::text) OR ((decided_at IS NOT NULL) AND (decided_by IS NOT NULL))));
ALTER TABLE usr.kyc_verification ADD CONSTRAINT kyc_verification_expiry_ck CHECK (((expires_at IS NULL) OR (decided_at IS NULL) OR (expires_at > decided_at)));
ALTER TABLE usr.kyc_verification ADD CONSTRAINT kyc_verification_pkey PRIMARY KEY (id);
ALTER TABLE usr.kyc_verification ADD CONSTRAINT kyc_verification_rejection_reason_ck CHECK (((status <> 'rejected'::text) OR (rejection_reason IS NOT NULL)));
ALTER TABLE usr.kyc_verification ADD CONSTRAINT kyc_verification_revocation_ck CHECK (((status <> 'revoked'::text) OR ((revoked_at IS NOT NULL) AND (revoked_by IS NOT NULL) AND (revocation_reason IS NOT NULL))));
ALTER TABLE usr.kyc_verification ADD CONSTRAINT kyc_verification_revoked_after_decision_ck CHECK (((revoked_at IS NULL) OR (decided_at IS NOT NULL)));
ALTER TABLE usr.kyc_verification ADD CONSTRAINT kyc_verification_status_ck CHECK ((status = ANY (ARRAY['submitted'::text, 'approved'::text, 'rejected'::text, 'revoked'::text])));
ALTER TABLE usr.users ADD CONSTRAINT users_country_code_ck CHECK (((country_code IS NULL) OR (country_code ~ '^[A-Z]{2}$'::text)));
ALTER TABLE usr.users ADD CONSTRAINT users_email_key UNIQUE (email);
ALTER TABLE usr.users ADD CONSTRAINT users_kyc_expiry_ck CHECK (((kyc_expires_at IS NULL) OR (kyc_verified_at IS NULL) OR (kyc_expires_at > kyc_verified_at)));
ALTER TABLE usr.users ADD CONSTRAINT users_kyc_status_ck CHECK ((kyc_status = ANY (ARRAY['none'::text, 'pending'::text, 'approved'::text, 'verified'::text, 'rejected'::text, 'expired'::text, 'revoked'::text])));
ALTER TABLE usr.users ADD CONSTRAINT users_kyc_verified_at_ck CHECK (((kyc_status <> 'verified'::text) OR (kyc_verified_at IS NOT NULL)));
ALTER TABLE usr.users ADD CONSTRAINT users_pkey PRIMARY KEY (id);
ALTER TABLE usr.users ADD CONSTRAINT users_role_ck CHECK ((role = ANY (ARRAY['USER'::text, 'MANAGER'::text, 'ADMIN'::text])));
ALTER TABLE ass.issuer ADD CONSTRAINT issuer_status_id_fkey FOREIGN KEY (status_id) REFERENCES ass.issuer_status(id);
ALTER TABLE ass.real_estate ADD CONSTRAINT real_estate_estate_type_fkey FOREIGN KEY (estate_type) REFERENCES ass.real_estate_type(id) ON DELETE RESTRICT;
ALTER TABLE ass.real_estate ADD CONSTRAINT real_estate_issuer_id_fkey FOREIGN KEY (issuer_id) REFERENCES ass.issuer(id) ON DELETE RESTRICT;
ALTER TABLE ass.real_estate ADD CONSTRAINT real_estate_status_id_fkey FOREIGN KEY (status_id) REFERENCES ass.real_estate_status(id);
ALTER TABLE ass.real_estate ADD CONSTRAINT real_estate_token_id_fkey FOREIGN KEY (token_id) REFERENCES blk.token(id) ON DELETE RESTRICT;
ALTER TABLE ass.real_estate_address ADD CONSTRAINT real_estate_address_real_estate_id_fkey FOREIGN KEY (real_estate_id) REFERENCES ass.real_estate(id) ON DELETE CASCADE;
ALTER TABLE ass.real_estate_media ADD CONSTRAINT real_estate_media_real_estate_id_fkey FOREIGN KEY (real_estate_id) REFERENCES ass.real_estate(id) ON DELETE CASCADE;
ALTER TABLE ass.real_estate_shares_config ADD CONSTRAINT fk_real_estate_shares_config_real_estate FOREIGN KEY (real_estate_id) REFERENCES ass.real_estate(id) ON DELETE CASCADE;
ALTER TABLE ass.real_estate_specification ADD CONSTRAINT fk_real_estate_specification_real_estate FOREIGN KEY (real_estate_id) REFERENCES ass.real_estate(id) ON DELETE CASCADE;
ALTER TABLE blk.contract_implementation ADD CONSTRAINT fk_contract_impl_chain FOREIGN KEY (chain_id) REFERENCES blk.chains(id);
ALTER TABLE blk.contract_instance ADD CONSTRAINT contract_instance_contract_implementation_id_fkey FOREIGN KEY (contract_implementation_id) REFERENCES blk.contract_implementation(id);
ALTER TABLE blk.contract_instance ADD CONSTRAINT contract_instance_parent_contract_id_fkey FOREIGN KEY (parent_contract_id) REFERENCES blk.contract_role(id);
ALTER TABLE blk.contract_instance ADD CONSTRAINT fk_contract_instance_chain FOREIGN KEY (chain_id) REFERENCES blk.chains(id);
ALTER TABLE blk.escrow_surplus_refunds ADD CONSTRAINT escrow_surplus_refunds_order_id_fkey FOREIGN KEY (order_id) REFERENCES iss.issuance_orders(id) ON DELETE RESTRICT;
ALTER TABLE blk.identity ADD CONSTRAINT identity_user_id_fkey FOREIGN KEY (user_id) REFERENCES usr.users(id) ON DELETE RESTRICT;
ALTER TABLE blk.identity ADD CONSTRAINT identity_wallet_id_fkey FOREIGN KEY (wallet_id) REFERENCES blk.user_wallet(id);
ALTER TABLE blk.token_transaction ADD CONSTRAINT token_transaction_token_id_fkey FOREIGN KEY (token_id) REFERENCES blk.token(id) ON DELETE CASCADE;
ALTER TABLE blk.user_wallet ADD CONSTRAINT user_wallet_user_id_fkey FOREIGN KEY (user_id) REFERENCES usr.users(id) ON DELETE RESTRICT;
ALTER TABLE blk.wallet_challenge ADD CONSTRAINT wallet_challenge_user_id_fkey FOREIGN KEY (user_id) REFERENCES usr.users(id) ON DELETE RESTRICT;
ALTER TABLE iss.issuance_order_fees ADD CONSTRAINT issuance_order_fees_order_fkey FOREIGN KEY (order_id) REFERENCES iss.issuance_orders(id) ON DELETE RESTRICT;
ALTER TABLE iss.issuance_order_payments ADD CONSTRAINT issuance_order_payments_order_fkey FOREIGN KEY (order_id) REFERENCES iss.issuance_orders(id) ON DELETE RESTRICT;
ALTER TABLE iss.issuance_order_payments ADD CONSTRAINT issuance_order_payments_recorded_by_fkey FOREIGN KEY (recorded_by_user_id) REFERENCES usr.users(id) ON DELETE RESTRICT;
ALTER TABLE iss.issuance_order_status_history ADD CONSTRAINT issuance_order_status_history_actor_fkey FOREIGN KEY (actor_user_id) REFERENCES usr.users(id) ON DELETE RESTRICT;
ALTER TABLE iss.issuance_order_status_history ADD CONSTRAINT issuance_order_status_history_order_fkey FOREIGN KEY (order_id) REFERENCES iss.issuance_orders(id) ON DELETE RESTRICT;
ALTER TABLE iss.issuance_order_status_history ADD CONSTRAINT issuance_order_status_history_to_status_fkey FOREIGN KEY (to_status_id) REFERENCES iss.issuance_order_statuses(id) ON DELETE RESTRICT;
ALTER TABLE iss.issuance_orders ADD CONSTRAINT fk_issuance_orders_asset FOREIGN KEY (asset_id) REFERENCES ass.real_estate(id) ON DELETE RESTRICT;
ALTER TABLE iss.issuance_orders ADD CONSTRAINT fk_issuance_orders_status FOREIGN KEY (status_id) REFERENCES iss.issuance_order_statuses(id);
ALTER TABLE iss.issuance_orders ADD CONSTRAINT fk_issuance_orders_user FOREIGN KEY (user_id) REFERENCES usr.users(id) ON DELETE RESTRICT;
ALTER TABLE rel.user_asset_favorite ADD CONSTRAINT fk_fav_asset FOREIGN KEY (real_estate_id) REFERENCES ass.real_estate(id) ON DELETE CASCADE;
ALTER TABLE rel.user_asset_favorite ADD CONSTRAINT fk_fav_user FOREIGN KEY (user_id) REFERENCES usr.users(id) ON DELETE CASCADE;
ALTER TABLE usr.kyc_verification ADD CONSTRAINT kyc_verification_decided_by_fkey FOREIGN KEY (decided_by) REFERENCES usr.users(id) ON DELETE RESTRICT;
ALTER TABLE usr.kyc_verification ADD CONSTRAINT kyc_verification_revoked_by_fkey FOREIGN KEY (revoked_by) REFERENCES usr.users(id) ON DELETE RESTRICT;
ALTER TABLE usr.kyc_verification ADD CONSTRAINT kyc_verification_user_id_fkey FOREIGN KEY (user_id) REFERENCES usr.users(id) ON DELETE RESTRICT;
CREATE UNIQUE INDEX issuer_lei_uk ON ass.issuer USING btree (lei_code) WHERE (lei_code IS NOT NULL);
CREATE UNIQUE INDEX issuer_registration_uk ON ass.issuer USING btree (country_code, registration_number) WHERE (registration_number IS NOT NULL);
CREATE INDEX real_estate_address_country_city_idx ON ass.real_estate_address USING btree (country_code, city);
CREATE INDEX real_estate_estate_type_idx ON ass.real_estate USING btree (estate_type);
CREATE INDEX real_estate_issuer_id_idx ON ass.real_estate USING btree (issuer_id);
CREATE INDEX real_estate_media_real_estate_position_idx ON ass.real_estate_media USING btree (real_estate_id, "position");
CREATE UNIQUE INDEX real_estate_media_single_cover_uk ON ass.real_estate_media USING btree (real_estate_id) WHERE is_cover;
CREATE INDEX real_estate_not_deleted_idx ON ass.real_estate USING btree (id) WHERE (deleted_at IS NULL);
CREATE UNIQUE INDEX real_estate_shares_config_compartment_ref_uk ON ass.real_estate_shares_config USING btree (compartment_ref) WHERE (compartment_ref IS NOT NULL);
CREATE UNIQUE INDEX real_estate_shares_config_real_estate_uk ON ass.real_estate_shares_config USING btree (real_estate_id);
CREATE UNIQUE INDEX real_estate_specification_real_estate_uk ON ass.real_estate_specification USING btree (real_estate_id);
CREATE INDEX real_estate_status_id_idx ON ass.real_estate USING btree (status_id);
CREATE UNIQUE INDEX real_estate_token_id_uk ON ass.real_estate USING btree (token_id) WHERE (token_id IS NOT NULL);
CREATE INDEX chain_event_quarantine_order_key_idx ON blk.chain_event_quarantine USING btree (cursor_name, chain_id, order_key_hex, block_number, log_index) WHERE ((resolved_at IS NULL) AND (order_key_hex IS NOT NULL));
CREATE INDEX chain_event_quarantine_unresolved_idx ON blk.chain_event_quarantine USING btree (cursor_name, chain_id, updated_at, id) WHERE (resolved_at IS NULL);
CREATE UNIQUE INDEX escrow_surplus_refunds_deposit_uidx ON blk.escrow_surplus_refunds USING btree (deposit_tx_hash, COALESCE(deposit_log_index, '-1'::integer));
CREATE INDEX escrow_surplus_refunds_pending_idx ON blk.escrow_surplus_refunds USING btree (updated_at, id) WHERE ((status)::text = 'PENDING'::text);
CREATE INDEX idx_address ON blk.contract_implementation USING btree (address);
CREATE INDEX idx_contract_address ON blk.contract_role USING btree (address);
CREATE INDEX idx_contract_cname ON blk.contract_role USING btree (contract_name);
CREATE INDEX idx_contract_name ON blk.contract_implementation USING btree (contract_name);
CREATE INDEX idx_contract_tx_hash ON blk.contract_role USING btree (tx_hash);
CREATE INDEX idx_eth_tx_block ON blk.eth_transaction USING btree (block_number);
CREATE INDEX idx_eth_tx_name ON blk.eth_transaction USING btree (tx_name);
CREATE INDEX idx_eth_tx_to ON blk.eth_transaction USING btree (to_address);
CREATE INDEX idx_identity_user_id ON blk.identity USING btree (user_id);
CREATE INDEX idx_identity_wallet_id ON blk.identity USING btree (wallet_id);
CREATE INDEX idx_tx_hash ON blk.contract_implementation USING btree (tx_hash);
CREATE INDEX idx_user_wallet_user_id ON blk.user_wallet USING btree (user_id);
CREATE UNIQUE INDEX token_salt_uk ON blk.token USING btree (salt) WHERE (salt IS NOT NULL);
CREATE UNIQUE INDEX user_wallet_one_active_per_user_idx ON blk.user_wallet USING btree (user_id) WHERE is_active;
CREATE INDEX wallet_challenge_user_idx ON blk.wallet_challenge USING btree (user_id, created_at DESC);
CREATE UNIQUE INDEX issuance_order_fees_order_code_uidx ON iss.issuance_order_fees USING btree (order_id, fee_code);
CREATE UNIQUE INDEX issuance_order_payments_idempotency_uidx ON iss.issuance_order_payments USING btree (recorded_by_user_id, idempotency_key) WHERE (idempotency_key IS NOT NULL);
CREATE UNIQUE INDEX issuance_order_payments_one_payment_uidx ON iss.issuance_order_payments USING btree (order_id) WHERE (kind = 'PAYMENT'::text);
CREATE UNIQUE INDEX issuance_order_payments_one_refund_uidx ON iss.issuance_order_payments USING btree (order_id) WHERE (kind = 'REFUND'::text);
CREATE UNIQUE INDEX issuance_order_payments_tx_hash_uidx ON iss.issuance_order_payments USING btree (tx_hash, COALESCE(log_index, '-1'::integer)) WHERE (tx_hash IS NOT NULL);
CREATE INDEX issuance_order_status_history_order_created_idx ON iss.issuance_order_status_history USING btree (order_id, created_at);
CREATE INDEX issuance_orders_asset_status_idx ON iss.issuance_orders USING btree (asset_id, status_id);
CREATE UNIQUE INDEX issuance_orders_delivery_tx_hash_uidx ON iss.issuance_orders USING btree (delivery_tx_hash) WHERE (delivery_tx_hash IS NOT NULL);
CREATE UNIQUE INDEX issuance_orders_idempotency_uidx ON iss.issuance_orders USING btree (user_id, idempotency_key) WHERE (idempotency_key IS NOT NULL);
CREATE INDEX issuance_orders_refund_tx_hash_idx ON iss.issuance_orders USING btree (refund_tx_hash) WHERE (refund_tx_hash IS NOT NULL);
CREATE UNIQUE INDEX issuance_orders_reversal_tx_hash_uidx ON iss.issuance_orders USING btree (reversal_tx_hash) WHERE (reversal_tx_hash IS NOT NULL);
CREATE INDEX issuance_orders_user_idx ON iss.issuance_orders USING btree (user_id);
CREATE UNIQUE INDEX kyc_verification_one_open_per_user_idx ON usr.kyc_verification USING btree (user_id) WHERE (status = 'submitted'::text);
CREATE INDEX kyc_verification_user_submitted_idx ON usr.kyc_verification USING btree (user_id, submitted_at DESC);
CREATE UNIQUE INDEX users_email_uk ON usr.users USING btree (lower((email)::text));
CREATE INDEX users_role_kyc_idx ON usr.users USING btree (role, kyc_status);
ALTER SEQUENCE ass.issuer_id_seq OWNED BY ass.issuer.id;
ALTER SEQUENCE ass.real_estate_media_id_seq OWNED BY ass.real_estate_media.id;
ALTER SEQUENCE blk.contract_id_seq OWNED BY blk.contract_role.id;
ALTER SEQUENCE blk.contract_implementation_id_seq OWNED BY blk.contract_implementation.id;
ALTER SEQUENCE blk.token_id_seq OWNED BY blk.token.id;
ALTER SEQUENCE blk.token_transaction_id_seq OWNED BY blk.token_transaction.id;
ALTER SEQUENCE iss.issuance_order_statuses_id_seq OWNED BY iss.issuance_order_statuses.id;
ALTER SEQUENCE iss.issuance_orders_id_seq OWNED BY iss.issuance_orders.id;
ALTER SEQUENCE rel.user_asset_favorite_id_seq OWNED BY rel.user_asset_favorite.id;
ALTER SEQUENCE usr.users_id_seq OWNED BY usr.users.id;
CREATE TRIGGER real_estate_sync_active_trg BEFORE INSERT OR UPDATE ON ass.real_estate FOR EACH ROW EXECUTE FUNCTION ass.real_estate_sync_active();
CREATE TRIGGER real_estate_sync_contract_address_trg BEFORE INSERT OR UPDATE OF token_id ON ass.real_estate FOR EACH ROW EXECUTE FUNCTION ass.real_estate_sync_contract_address();
CREATE TRIGGER issuance_order_status_history_append_only_trg BEFORE DELETE OR UPDATE ON iss.issuance_order_status_history FOR EACH ROW EXECUTE FUNCTION iss.issuance_order_status_history_append_only();
CREATE TRIGGER kyc_verification_sync_user_trg AFTER INSERT OR DELETE OR UPDATE ON usr.kyc_verification FOR EACH ROW EXECUTE FUNCTION usr.kyc_verification_sync_user();
INSERT INTO ass.issuer_status (id, code, label, is_final) VALUES (1, 'draft', 'Brouillon', 'f') ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.issuer_status (id, code, label, is_final) VALUES (2, 'active', 'Actif', 'f') ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.issuer_status (id, code, label, is_final) VALUES (3, 'suspended', 'Suspendu', 'f') ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.issuer_status (id, code, label, is_final) VALUES (4, 'dissolved', 'Dissous', 't') ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.payment_frequency_type (id, name) VALUES (1, 'MINUTE') ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.payment_frequency_type (id, name) VALUES (2, 'HOUR') ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.payment_frequency_type (id, name) VALUES (3, 'DAY') ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.payment_frequency_type (id, name) VALUES (4, 'MONTH') ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.payment_frequency_type (id, name) VALUES (5, 'YEAR') ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.real_estate_status (id, code, label, is_final, is_public, "position") VALUES (1, 'draft', 'Brouillon', 'f', 'f', 10) ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.real_estate_status (id, code, label, is_final, is_public, "position") VALUES (2, 'in_review', 'En revue', 'f', 'f', 20) ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.real_estate_status (id, code, label, is_final, is_public, "position") VALUES (3, 'published', 'Publié', 'f', 't', 30) ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.real_estate_status (id, code, label, is_final, is_public, "position") VALUES (4, 'fundraising', 'En levée', 'f', 't', 40) ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.real_estate_status (id, code, label, is_final, is_public, "position") VALUES (5, 'funded', 'Financé', 'f', 't', 50) ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.real_estate_status (id, code, label, is_final, is_public, "position") VALUES (6, 'closed', 'Clôturé', 't', 'f', 60) ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.real_estate_status (id, code, label, is_final, is_public, "position") VALUES (7, 'cancelled', 'Annulé', 't', 'f', 70) ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.real_estate_type (id, name, active) VALUES (1, 'building', 't') ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.real_estate_type (id, name, active) VALUES (2, 'business building', 't') ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.real_estate_type (id, name, active) VALUES (3, 'local commercial', 't') ON CONFLICT (id) DO NOTHING;
INSERT INTO ass.real_estate_type (id, name, active) VALUES (4, 'warehouse', 't') ON CONFLICT (id) DO NOTHING;
INSERT INTO blk.chains (id, name, network, is_evm, rpc_url, explorer_url, native_symbol) VALUES (8453, 'Base', 'mainnet', 't', NULL, 'https://basescan.org', 'ETH') ON CONFLICT (id) DO NOTHING;
INSERT INTO blk.chains (id, name, network, is_evm, rpc_url, explorer_url, native_symbol) VALUES (84532, 'Base Sepolia', 'testnet', 't', NULL, 'https://sepolia.basescan.org', 'ETH') ON CONFLICT (id) DO NOTHING;
INSERT INTO iss.issuance_order_statuses (id, code, label, is_final, counts_as_reserved) VALUES (1, 'CREATED', 'Order created', 'f', 'f') ON CONFLICT (id) DO NOTHING;
INSERT INTO iss.issuance_order_statuses (id, code, label, is_final, counts_as_reserved) VALUES (2, 'AWAITING_PAYMENT', 'Awaiting payment', 'f', 't') ON CONFLICT (id) DO NOTHING;
INSERT INTO iss.issuance_order_statuses (id, code, label, is_final, counts_as_reserved) VALUES (4, 'PAYMENT_CONFIRMED', 'Payment confirmed', 'f', 't') ON CONFLICT (id) DO NOTHING;
INSERT INTO iss.issuance_order_statuses (id, code, label, is_final, counts_as_reserved) VALUES (5, 'CLOSED', 'Order executed', 't', 't') ON CONFLICT (id) DO NOTHING;
INSERT INTO iss.issuance_order_statuses (id, code, label, is_final, counts_as_reserved) VALUES (6, 'CANCELLED', 'Order cancelled', 't', 'f') ON CONFLICT (id) DO NOTHING;
INSERT INTO iss.issuance_order_statuses (id, code, label, is_final, counts_as_reserved) VALUES (7, 'EXPIRED', 'Reservation expired', 't', 'f') ON CONFLICT (id) DO NOTHING;
INSERT INTO iss.issuance_order_statuses (id, code, label, is_final, counts_as_reserved) VALUES (8, 'DELIVERY_IN_PROGRESS', 'Delivery in progress', 'f', 't') ON CONFLICT (id) DO NOTHING;
INSERT INTO iss.issuance_order_statuses (id, code, label, is_final, counts_as_reserved) VALUES (9, 'DELIVERY_FAILED', 'Delivery failed', 'f', 't') ON CONFLICT (id) DO NOTHING;
INSERT INTO iss.issuance_order_statuses (id, code, label, is_final, counts_as_reserved) VALUES (10, 'DELIVERED', 'Tokens delivered', 'f', 't') ON CONFLICT (id) DO NOTHING;
INSERT INTO iss.issuance_order_statuses (id, code, label, is_final, counts_as_reserved) VALUES (11, 'REVERSAL_IN_PROGRESS', 'Reversal in progress', 'f', 't') ON CONFLICT (id) DO NOTHING;
INSERT INTO iss.issuance_order_statuses (id, code, label, is_final, counts_as_reserved) VALUES (12, 'REVERSAL_FAILED', 'Reversal failed', 'f', 't') ON CONFLICT (id) DO NOTHING;
INSERT INTO iss.issuance_order_statuses (id, code, label, is_final, counts_as_reserved) VALUES (13, 'REFUND_PENDING', 'Refund pending', 'f', 'f') ON CONFLICT (id) DO NOTHING;
INSERT INTO iss.issuance_order_statuses (id, code, label, is_final, counts_as_reserved) VALUES (14, 'REFUNDED', 'Refunded', 't', 'f') ON CONFLICT (id) DO NOTHING;
SELECT setval(pg_get_serial_sequence('ass.issuer_status', 'id'), (SELECT COALESCE(max(id), 0) + 1 FROM ass.issuer_status), false);
SELECT setval(pg_get_serial_sequence('ass.payment_frequency_type', 'id'), (SELECT COALESCE(max(id), 0) + 1 FROM ass.payment_frequency_type), false);
SELECT setval(pg_get_serial_sequence('ass.real_estate_status', 'id'), (SELECT COALESCE(max(id), 0) + 1 FROM ass.real_estate_status), false);
SELECT setval(pg_get_serial_sequence('ass.real_estate_type', 'id'), (SELECT COALESCE(max(id), 0) + 1 FROM ass.real_estate_type), false);
SELECT setval(pg_get_serial_sequence('iss.issuance_order_statuses', 'id'), (SELECT COALESCE(max(id), 0) + 1 FROM iss.issuance_order_statuses), false);
COMMENT ON COLUMN ass.issuer.wallet_address IS 'Default EIP-55 EVM wallet receiving net primary-issuance proceeds for assets issued by this vehicle, unless overridden per asset.';
COMMENT ON COLUMN ass.real_estate.active IS 'Projection of status_id through ass.real_estate_status.is_public, maintained by real_estate_sync_active_trg. Read-only in practice: writing it has no effect, the trigger recomputes it from status_id on every write. It exists because the listing and the detail queries filter on it; status_id is the value to set.';
COMMENT ON COLUMN ass.real_estate.created_at IS 'Creation instant. Timestamptz like every other date of the table: a registry compares instants, not wall clocks.';
COMMENT ON COLUMN ass.real_estate.deleted_at IS 'Soft deletion timestamp. NULL means the asset exists. Non-NULL implies status_id = 7 (cancelled) and forbids tokenization.';
COMMENT ON COLUMN ass.real_estate.imageurl IS 'Legacy cover image. The gallery of ass.real_estate_media is the model going forward; this column is kept until the front stops reading it.';
COMMENT ON COLUMN ass.real_estate.issuer_id IS 'The legal vehicle issuing the shares. Mandatory: a token represents a stake in an issuer, never in the walls themselves (decision A1). The API refuses a creation without it (400); this constraint answers for every other writer.';
COMMENT ON COLUMN ass.real_estate_shares_config.max_shares_per_investor IS 'Ceiling of shares a single investor may hold of this property. NULL while the property is a draft; required before tokenisation and passed to MaxBalanceModule in M3-7 (D35). max_investment, an amount, stays unused (D27).';
COMMENT ON COLUMN ass.real_estate_shares_config.payout_wallet_address IS 'Optional asset-level EIP-55 wallet overriding ass.issuer.wallet_address for primary-issuance proceeds of this compartment.';
COMMENT ON COLUMN ass.real_estate_status.is_public IS 'Whether an asset in this status is served to the public — and, since 000021, the single source of ass.real_estate.active. Changing it here does not update assets already stored: any migration that does must follow with UPDATE ass.real_estate SET status_id = status_id on the affected rows.';
COMMENT ON TABLE blk.chain_cursor IS 'Last fully reconciled block number per on-chain event watcher, enabling gapless catch-up via eth_getLogs after restarts or WebSocket disconnects.';
COMMENT ON COLUMN blk.chain_cursor.contract_address IS 'EIP-55 address of the watched contract; redeploying to a new address resets the cursor for that watcher.';
COMMENT ON COLUMN blk.chain_cursor.last_block IS 'Highest block number whose relevant logs have all been processed idempotently.';
COMMENT ON TABLE blk.chain_event_quarantine IS 'Durable dead-letter store for on-chain logs that repeatedly fail ingestion so head scanning can advance after bounded retries without losing raw event payloads.';
COMMENT ON TABLE blk.contract_instance IS 'contracts deployed by trex suite';
COMMENT ON TABLE blk.contract_role IS 'Directory of the platform singletons: which address plays which role (TREX_FACTORY, CLAIM_ISSUER, TRANSFER_RESTRICTION_MODULE, SHARED_IRS). A designation, not an inventory - contract_instance records what was deployed. contract_name is the business key and the only lookup path.';
COMMENT ON COLUMN blk.contract_role.address IS 'Not unique: a T-REX suite has no address of its own, so the same contract legitimately holds several roles. Canonical form is EIP-55 checksummed, the form common.Address.Hex() produces; readers must canonicalise any address they receive before comparing, since this is a case-sensitive varchar.';
COMMENT ON COLUMN blk.contract_role.contract_name IS 'The role played, not the contract type. Unique: every reader resolves a role through this column alone. Mind the distinction with the implementation key - IDENTITY_REGISTRY_STORAGE names the deployed logic in contract_implementation, while SHARED_IRS names the role of being the one investor whitelist shared by every token.';
COMMENT ON COLUMN blk.contract_role.tx_hash IS 'Not unique: one factory transaction deploys six contracts, so several roles legitimately share the transaction that created them.';
COMMENT ON TABLE blk.escrow_surplus_refunds IS 'Durable recovery ledger for on-chain escrow deposits arriving on orders already paid off-chain or closed, guaranteeing automatic refund across restarts.';
COMMENT ON COLUMN blk.token.salt IS 'Salt handed to the T-REX factory at deployment. Built by defineSalt as "re-<asset id>" for a tokenised asset, and equal to token_name for the manual POST /contract/token path. It is what tokenForPublication resolves on before deploying, so that a deployment interrupted before the asset was bound can be adopted on replay instead of being deployed twice. Derived from a primary key, it is stable even when the title — and therefore token_name — changes. NULL means "not recorded", which is the case for every token created before this migration that carries no asset.';
COMMENT ON COLUMN blk.token.token_name IS 'Visible name of the token, built as "Tooken <title> #<asset id>" by defineTokenName. Unique because it is the idempotency key CreateToken resolves on: two tokens sharing a name would let a replayed deployment bind an asset to the wrong contract address.';
COMMENT ON COLUMN blk.user_wallet.custody IS 'custodial = generated by the platform (control is implied) | external = brought by the investor (a signed challenge is required before minting to it).';
COMMENT ON TABLE blk.wallet_challenge IS 'Single-use EIP-191 ownership challenges signed by investors to bind an external EVM wallet to their account.';
COMMENT ON COLUMN blk.wallet_challenge.nonce IS '32 random bytes encoded as 0x plus 64 hex digits, consumed at most once before expires_at.';
COMMENT ON COLUMN blk.wallet_challenge.onchain_started IS 'True once on-chain identity or ERC-3643 balance migration has started, pinning the user to completing this target wallet rotation even if the process restarts.';
COMMENT ON COLUMN blk.wallet_challenge.reserved_at IS 'Timestamp set under wallet lock before starting on-chain wallet rotation so slow block confirmation cannot expire the challenge mid-flight.';
COMMENT ON COLUMN blk.wallet_challenge.source_wallet_address IS 'Previous active wallet recorded before on-chain balance migration begins so interrupted rotations can be resumed deterministically.';
COMMENT ON TABLE iss.issuance_order_fees IS 'What makes up iss.issuance_orders.fee_amount. The consistency between the two is a service rule (M3-3), not a constraint: a CHECK cannot sum another table.';
COMMENT ON TABLE iss.issuance_order_payments IS 'Money in and out for an order: either a bank transfer declared by an ADMIN (MANUAL) or a stablecoin transfer observed on-chain (ONCHAIN). That amount equals iss.issuance_orders.amount_due is checked by the application service, not here: a CHECK cannot read another table.';
COMMENT ON COLUMN iss.issuance_order_payments.log_index IS 'Zero-based event index within the transaction receipt for ONCHAIN payments and refunds, allowing distinct events in a batched smart-wallet transaction to coexist while remaining idempotent on replay.';
COMMENT ON COLUMN iss.issuance_order_payments.tx_hash IS 'On-chain transaction hash of an ONCHAIN payment or refund. NULL for MANUAL bank transfers, which carry no blockchain transaction.';
COMMENT ON TABLE iss.issuance_order_status_history IS 'Append-only trail of every status change of an order. Written in the same transaction as iss.issuance_orders.status_id (T5).';
COMMENT ON COLUMN iss.issuance_order_status_history.from_status_id IS 'The status the order left. NULL on the first row of an order. Deliberately not a foreign key: a withdrawn status (3 PAYMENT_PENDING, removed by 000027) must stay readable here after it has left the referential.';
COMMENT ON TABLE iss.issuance_order_statuses IS 'The thirteen states an issuance order can hold. Ids are part of the contract since 000027: the CHECK constraints I4, I5 and I6 name them and cannot join. Id 3 (PAYMENT_PENDING) was withdrawn and is never reused.';
COMMENT ON COLUMN iss.issuance_order_statuses.counts_as_reserved IS 'Un ordre dans ce statut immobilise-t-il les parts commandees ? FALSE uniquement pour les etats qui les relachent (annulation, expiration, refus, echec). Tout nouveau statut doit fixer ce drapeau explicitement.';
COMMENT ON COLUMN iss.issuance_orders.amount_due IS 'gross_amount + fee_amount. What the ADMIN compares a declared payment against (M3-6).';
COMMENT ON COLUMN iss.issuance_orders.delivery_raw_tx IS 'Signed RLP transaction bytes for an in-flight non-idempotent delivery mint so retries re-broadcast the exact same transaction instead of signing a second mint.';
COMMENT ON COLUMN iss.issuance_orders.delivery_tx_hash IS 'Hash of the mint that delivered the shares. Written before waiting for the receipt (M3-8), so a crash mid-wait leaves the proof behind.';
COMMENT ON COLUMN iss.issuance_orders.delivery_tx_nonce IS 'Platform signer nonce bound to an in-flight non-idempotent delivery mint, cleared once confirmed or proven excluded on-chain.';
COMMENT ON COLUMN iss.issuance_orders.fee_amount IS 'Sum of the fee lines charged to the investor. Kept beside the lines rather than derived from them, because the order is read far more often than its breakdown.';
COMMENT ON COLUMN iss.issuance_orders.gross_amount IS 'round(quantity * unit_price, 2). The rounding rule belongs to the database (I3): PostgreSQL rounds a half away from zero, and M3-3 has to agree with it.';
COMMENT ON COLUMN iss.issuance_orders.idempotency_key IS 'Key sent by the client. The unique index below is the lock: two simultaneous requests carrying the same key, one inserts and the other reads back (T9).';
COMMENT ON COLUMN iss.issuance_orders.payout_wallet_address IS 'Resolved payout wallet (COALESCE of shares_config.payout_wallet_address and issuer.wallet_address) frozen when the order is placed, so later issuer edits cannot redirect funds of an existing order.';
COMMENT ON COLUMN iss.issuance_orders.refund_reason IS 'PLATFORM or INVESTOR_REQUEST (D36). Who caused the refund decides who bears the cost, so it is recorded, not inferred.';
COMMENT ON COLUMN iss.issuance_orders.refund_tx_hash IS 'Transaction hash of an on-chain escrow refund or emergency reclaim. NULL for orders that were not refunded on-chain.';
COMMENT ON COLUMN iss.issuance_orders.reservation_expires_at IS 'End of the share reservation. Until it passes, the shares are held out of the stock; past it, an unpaid order is EXPIRED. Kept once the order is paid, as part of its history. The duration is ORDER_RESERVATION_TTL (D28, M3-3).';
COMMENT ON COLUMN iss.issuance_orders.reversal_raw_tx IS 'Signed RLP transaction bytes for an in-flight share-reversal burn so retries re-broadcast the exact same transaction instead of signing a second burn.';
COMMENT ON COLUMN iss.issuance_orders.reversal_tx_hash IS 'Hash of the burn that took the shares back (M3-9).';
COMMENT ON COLUMN iss.issuance_orders.reversal_tx_nonce IS 'Platform signer nonce bound to an in-flight share-reversal burn, cleared once confirmed or proven excluded on-chain.';
COMMENT ON COLUMN iss.issuance_orders.unit_price IS 'Copy of ass.real_estate_shares_config.price_per_share at the time of the order. Same type as the source, so no precision is lost on the way in.';
COMMENT ON TABLE usr.kyc_verification IS 'History of KYC decisions. The source of truth: usr.users.kyc_* is a projection of this table, maintained by trigger (000025).';
COMMENT ON COLUMN usr.kyc_verification.declared_country_code IS 'ISO 3166-1 alpha-2, as declared and verified. Converted to numeric only when writing to the IdentityRegistry (M2-4).';
COMMENT ON COLUMN usr.kyc_verification.declared_full_name IS 'Name as declared and verified at that moment. Deliberately duplicated from usr.users: a past verification must keep attesting what was actually checked (D11).';
COMMENT ON COLUMN usr.kyc_verification.expires_at IS 'End of validity. An approved row past this date is no longer valid even though its status still says approved — always evaluate both.';
COMMENT ON COLUMN usr.kyc_verification.status IS 'submitted | approved | rejected | revoked. Never "expired": an expiry is derived from expires_at, because nothing writes it.';
COMMENT ON COLUMN usr.users.country_code IS 'Projection of the country of the latest approved KYC. Never written by hand, never modifiable by the user (D11). The on-chain copy lives in the shared IdentityRegistryStorage.';
COMMENT ON CONSTRAINT issuer_wallet_address_ck ON ass.issuer IS 'When set, wallet_address is 0x followed by 40 hexadecimal digits; EIP-55 canonicalisation is enforced by the service layer.';
COMMENT ON CONSTRAINT real_estate_active_requires_token_ck ON ass.real_estate IS 'No asset can be on sale without a token behind it. Added NOT VALID by 000021 so the legacy rows would not block it, validated by 000022 once they were cleared — so it now holds for stored rows as well as new ones.';
COMMENT ON CONSTRAINT real_estate_shares_config_max_shares_ck ON ass.real_estate_shares_config IS 'I10: NULL, or in ]0 ; total_shares]. Zero would mean nobody may buy anything — a listing that cannot be invested in, written by accident. Above total_shares it is not a ceiling, just a number that reads like one.';
COMMENT ON CONSTRAINT real_estate_shares_config_payout_wallet_ck ON ass.real_estate_shares_config IS 'When set, payout_wallet_address is 0x followed by 40 hexadecimal digits.';
COMMENT ON CONSTRAINT fk_issuance_orders_asset ON iss.issuance_orders IS 'RESTRICT, not CASCADE: an order is a financial record and must survive the removal of the listing. Assets are retired with status_id = 7 and deleted_at, never with a DELETE.';
COMMENT ON CONSTRAINT issuance_order_fees_amount_ck ON iss.issuance_order_fees IS 'I8: the rate is a percentage between 0 and 100, like ass.real_estate_shares_config.entry_fee_rate, and the amount is round(base * rate / 100, 2). The database arbitrates the rounding so that five writers cannot each pick their own.';
COMMENT ON CONSTRAINT issuance_order_fees_code_ck ON iss.issuance_order_fees IS 'T7: only entry fees exist in M3. A fee type nobody can compute is a line that shows on an invoice and reconciles with nothing.';
COMMENT ON CONSTRAINT issuance_order_payments_amount_ck ON iss.issuance_order_payments IS 'I9: a movement of zero is not a payment, and a negative one is a refund written the wrong way round — the kind column is where the direction lives.';
COMMENT ON CONSTRAINT issuance_order_payments_kind_ck ON iss.issuance_order_payments IS 'T8: money comes in or goes out, there is no third direction. The sign is carried by the kind and not by the amount, so no query can forget to look at it.';
COMMENT ON CONSTRAINT issuance_order_payments_log_index_ck ON iss.issuance_order_payments IS 'When set, log_index belongs to an ONCHAIN row and is a non-negative receipt log position.';
COMMENT ON CONSTRAINT issuance_order_payments_mode_ck ON iss.issuance_order_payments IS 'A MANUAL row carries the ADMIN who recorded it and no tx_hash; an ONCHAIN row carries its tx_hash and no human actor. Written as two implications so an unknown provider falls through alphabetically to issuance_order_payments_provider_ck.';
COMMENT ON CONSTRAINT issuance_order_payments_provider_ck ON iss.issuance_order_payments IS 'A payment or refund is either declared off-chain by an ADMIN (MANUAL) or observed on-chain from a payment contract event (ONCHAIN).';
COMMENT ON CONSTRAINT issuance_order_payments_tx_hash_ck ON iss.issuance_order_payments IS 'A transaction hash, when present, is 0x followed by 64 hexadecimal digits.';
COMMENT ON CONSTRAINT issuance_order_status_history_transition_ck ON iss.issuance_order_status_history IS 'I-history: a transition goes somewhere. A row from a status to itself is a write that happened for a reason nobody recorded, and it would show up on the timeline the front renders.';
COMMENT ON CONSTRAINT issuance_order_status_history_tx_hash_ck ON iss.issuance_order_status_history IS 'I2: a transaction hash is 0x and 64 hex digits. A truncated hash looks like a proof and finds nothing on a block explorer.';
COMMENT ON CONSTRAINT issuance_orders_amounts_ck ON iss.issuance_orders IS 'I3: the five frozen amounts are all NULL (a draft) or all set (a priced order), and when set, gross = round(quantity * unit_price, 2), fee >= 0, due = gross + fee. A half-priced order reads as priced and cannot be paid.';
COMMENT ON CONSTRAINT issuance_orders_awaiting_payment_ck ON iss.issuance_orders IS 'I4: status 2 AWAITING_PAYMENT reserves shares, so it needs an end date and a price. Compared to created_at and not now(), because a CHECK re-fires on every UPDATE and M3-4 must still be able to write EXPIRED onto a row whose date has passed.';
COMMENT ON CONSTRAINT issuance_orders_delivered_hash_ck ON iss.issuance_orders IS 'I5: statuses 10 DELIVERED, 5 CLOSED, 11 REVERSAL_IN_PROGRESS and 12 REVERSAL_FAILED all claim the shares were minted. The hash is what backs the claim — and what a reversal reads to know what to burn.';
COMMENT ON CONSTRAINT issuance_orders_delivery_tx_hash_ck ON iss.issuance_orders IS 'I2: a transaction hash is 0x and 64 hex digits.';
COMMENT ON CONSTRAINT issuance_orders_payout_wallet_ck ON iss.issuance_orders IS 'When set, payout_wallet_address is 0x followed by 40 hexadecimal digits.';
COMMENT ON CONSTRAINT issuance_orders_refund_has_reason_ck ON iss.issuance_orders IS 'I6: statuses 13 REFUND_PENDING and 14 REFUNDED send money back. Why it went back is the question asked months later, and it has no answer unless it is written at the time.';
COMMENT ON CONSTRAINT issuance_orders_refund_reason_ck ON iss.issuance_orders IS 'I7: a refund reason is PLATFORM or INVESTOR_REQUEST (D36). Free text here would be a field nobody could group by when the question is how much the platform refunded of its own doing.';
COMMENT ON CONSTRAINT issuance_orders_refund_tx_hash_ck ON iss.issuance_orders IS 'A transaction hash, when present, is 0x followed by 64 hexadecimal digits.';
COMMENT ON CONSTRAINT issuance_orders_reversal_tx_hash_ck ON iss.issuance_orders IS 'I2: a transaction hash is 0x and 64 hex digits.';
