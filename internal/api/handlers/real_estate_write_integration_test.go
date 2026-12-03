//go:build integration

// End-to-end coverage of the real estate write endpoints, against a real
// PostgreSQL migrated to the latest version. Nothing here is mocked: the
// transactions, the triggers of migrations 000006 and 000008 and the CHECK
// constraints of 000011 are part of what is being tested, and none of them
// exists in a fake.
//
// Run it with a disposable database:
//
//	docker run -d --name pgtest -e POSTGRES_PASSWORD=pw -e POSTGRES_DB=tooken \
//	    -p 55444:5432 postgres:16
//	# apply tools/db/migrations in order, then:
//	TEST_DATABASE_URL="postgres://postgres:pw@localhost:55444/tooken?sslmode=disable" \
//	    go test -tags integration ./internal/api/handlers/
package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	assetsService "github.com/TookenOrg/tooken-services/internal/assets_managements/services"
	authUtils "github.com/TookenOrg/tooken-services/internal/auth/utils"
	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/internal/middleware"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/gin-gonic/gin"
	_ "github.com/lib/pq"
)

// fakeTokenDeployer stands in for the blockchain module, so the publication
// path can be exercised without a chain, a private key or a deployed factory.
// Without it the suite stops at "contract 'TREX_FACTORY' not found", and three
// cases fail for a reason that has nothing to do with what they assert.
//
// It writes a real row rather than returning a number it made up:
// real_estate_token_id_fkey points at blk.token(id), so an invented identifier
// is refused by the database — and a fake that cannot be bound would prove
// nothing about a path whose whole job is binding.
//
// The name and symbol come from the request untouched. defineTokenName builds
// them from the asset identifier, so they are unique across runs on their own,
// and token_name_unique (000019) stays satisfied without help.
type fakeTokenDeployer struct {
	db *sql.DB

	calls   int
	gotReq  server.CreateTokenRequest
	gotSalt string
	err     error
}

var _ assetsService.TokenDeployer = (*fakeTokenDeployer)(nil)

func (f *fakeTokenDeployer) CreateTokenWithSalt(_ context.Context, req server.CreateTokenRequest, salt string) (int, server.TokenInfos, error) {
	f.calls++
	f.gotReq = req
	f.gotSalt = salt

	if f.err != nil {
		return 0, server.TokenInfos{}, f.err
	}

	// token_addr_check demands ^0x[a-fA-F0-9]{40}$, and the address has to
	// differ from one deployment to the next as it would on a chain.
	//
	// The salt is written because production writes it: InsertToken persists it,
	// and it is what a replay resolves on. A fake that skipped it would make
	// GetTokenBySalt below answer "nothing" forever, and the recovery path would
	// never be exercised by this suite.
	var (
		id   int
		addr string
	)
	if err := f.db.QueryRow(`
	    INSERT INTO blk.token (address, token_name, symbol, nb_decimal, salt)
	    VALUES ('0x' || lpad(md5(random()::text), 40, '0'), $1, $2, $3, $4)
	    RETURNING id, address`,
		req.TokenName, req.Symbol, req.NbDecimal, salt).Scan(&id, &addr); err != nil {
		return 0, server.TokenInfos{}, err
	}

	return id, server.TokenInfos{
		Id:        id,
		Address:   addr,
		TokenName: req.TokenName,
		Symbol:    req.Symbol,
		Salt:      &salt,
		NbDecimal: int64(req.NbDecimal),
	}, nil
}

// GetTokenBySalt runs the real query rather than returning a canned answer: this
// fake stands in for the chain, not for the database, and everything it writes is
// a real row. A missing salt is a normal outcome — a first publication — so it is
// reported as "no token", not as an error.
func (f *fakeTokenDeployer) GetTokenBySalt(_ context.Context, salt string, _ bool) (*server.TokenInfos, error) {
	var (
		id   int
		addr string
	)
	err := f.db.QueryRow(`SELECT id, address FROM blk.token WHERE salt = $1`, salt).Scan(&id, &addr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return &server.TokenInfos{Id: id, Address: addr, Salt: &salt}, nil
}

func TestRealEstateWriteEndpoints(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	logger.Init(true)
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	globals.DB = db
	if err := middleware.InitAuth("../../../api/openapi.yaml"); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group(globals.BaseURL)
	g.Use(middleware.AutoAuthMiddleware())
	// Everything is wired exactly as production wires it, then the one
	// dependency that reaches a chain is swapped out. Building the whole
	// Handler by hand would freeze today's field list into the test; taking the
	// real one and replacing a single field keeps it honest the day another
	// service is added.
	//
	// The test lives in package handlers, so no seam has to be opened in the
	// production code to do this.
	deployer := &fakeTokenDeployer{db: db}
	h := NewHandler()
	h.realEstateSvc = assetsService.NewService(deployer)
	server.RegisterHandlers(g, h)

	// The referential is empty in a freshly migrated database, and every write
	// below points at type 1. Seeding it here keeps the suite runnable from the
	// migrations alone, without a manual step to forget.
	if _, err := db.Exec(`
	    INSERT INTO ass.real_estate_type (id, name) VALUES (1, 'Apartment')
	    ON CONFLICT (id) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
	    INSERT INTO ass.payment_frequency_type (id, name) VALUES (1, 'Year')
	    ON CONFLICT (id) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	// iss.issuance_order_statuses is deliberately not seeded here. Migration
	// 000027 writes the whole referential itself, by explicit id, so any database
	// at version 27 or above already holds it. The seed this suite used to carry
	// listed the codes of 000010 with ON CONFLICT DO NOTHING: on a migrated
	// database it would have done nothing for six of them and silently brought
	// back 3 PAYMENT_PENDING, the status 000027 withdraws.

	// issuer_id is NOT NULL since migration 000016, and every asset written
	// below names vehicle 1. Seeded here for the same reason as the two
	// referentials above: the suite must run from the migrations alone.
	if _, err := db.Exec(`
	    INSERT INTO ass.issuer (id, name, legal_form, country_code, status_id)
	    VALUES (1, 'Tooken Securitisation SA', 'SA', 'LU', 1)
	    ON CONFLICT (id) DO NOTHING`); err != nil {
		t.Fatal(err)
	}

	// The two tokens below name users 1 and 2, and iss.issuance_orders carries a
	// foreign key to usr.users. A token that names a user the database does not
	// hold works until the first write that joins on him, and then fails naming
	// a column rather than the missing row, so the users come first.
	//
	// DO NOTHING rather than DO UPDATE: the signup cases in this same package
	// create their own users, and repairing rows they own would make one suite
	// depend on the order the other ran in.
	if _, err := db.Exec(`
	    INSERT INTO usr.users (id, full_name, email, password, role) VALUES
	        (1, 'Test Manager', 'm@t.lu', 'x', 'MANAGER'),
	        (2, 'Test User',    'u@t.lu', 'x', 'USER')
	    ON CONFLICT (id) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	// Identifiers written by hand leave the sequence behind them, and the next
	// signup would then ask for one that is already taken. Signup runs in this
	// same package, so the sequence is pushed past whatever the table holds.
	if _, err := db.Exec(`
	    SELECT setval(pg_get_serial_sequence('usr.users', 'id'),
	                  GREATEST((SELECT max(id) FROM usr.users), 1))`); err != nil {
		t.Fatal(err)
	}

	mgr, _ := authUtils.GenerateJWT(1, "m@t.lu", authUtils.RoleManager)
	usr, _ := authUtils.GenerateJWT(2, "u@t.lu", authUtils.RoleUser)

	do := func(method, url, token, body string) (int, string) {
		var b *bytes.Buffer = bytes.NewBufferString(body)
		req := httptest.NewRequest(method, globals.BaseURL+url, b)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}

	// An issuer is part of what a published offer must name, so the referential
	// needs one before an asset can be born visible — and it must be ACTIVE:
	// CreateRealEstate silently falls back to draft behind a vehicle that is
	// not yet standing, which would turn the assertion below into a false
	// failure. DO UPDATE rather than DO NOTHING so a database left over from an
	// earlier run is repaired instead of poisoning the case.
	if _, err := db.Exec(`
	    INSERT INTO ass.issuer (id, name, legal_form, registration_number, wallet_address, status_id)
	    VALUES (1, 'Tooken RE I', 'SA', 'B999999', '0x1111111111111111111111111111111111111111', 2)
	    ON CONFLICT (id) DO UPDATE
	        SET registration_number = EXCLUDED.registration_number,
	            wallet_address      = EXCLUDED.wallet_address,
	            status_id           = EXCLUDED.status_id`); err != nil {
		t.Fatal(err)
	}

	payload := `{
      "title": "Villa Belair",
      "description": "Nice",
      "estate_type_id": 1,
      "issuer_id": 1,
      "address": {"street":"12 rue de la Gare","postal_code":"L-1611","city":"Luxembourg","country_code":"lu","latitude":"49.611622","longitude":"6.131935"},
      "specification": {"surface_area":"128.50","bedroom_number":4,"energy_class":"c"},
      "configuration": {"total_shares":"1500","price_per_share":"199.99","currency_code":"eur","yield":"4.25","payment_frequency":1,"payment_frequency_type_id":1,"entry_fee_rate":"2.5","max_shares_per_investor":"50"},
      "media": [{"url":"https://x/1.jpg","is_cover":true},{"url":"https://x/2.jpg"}]
    }`

	t.Run("anonymous cannot create", func(t *testing.T) {
		code, body := do("POST", "/assets/real-estates", "", payload)
		t.Logf("%d %s", code, body)
		if code != http.StatusUnauthorized {
			t.Errorf("want 401 got %d", code)
		}
	})
	t.Run("plain user cannot create", func(t *testing.T) {
		code, body := do("POST", "/assets/real-estates", usr, payload)
		t.Logf("%d %s", code, body)
		if code != http.StatusForbidden {
			t.Errorf("want 403 got %d", code)
		}
	})

	var id int
	t.Run("manager creates", func(t *testing.T) {
		code, body := do("POST", "/assets/real-estates", mgr, payload)
		t.Logf("%d %s", code, body)
		if code != http.StatusCreated {
			t.Fatalf("want 201 got %d", code)
		}
		var re map[string]any
		json.Unmarshal([]byte(body), &re)
		id = int(re["id"].(float64))
		if re["active"] != false || re["status"] != "draft" {
			t.Errorf("asset born visible: %v %v", re["active"], re["status"])
		}
		cfg := re["configuration"].(map[string]any)
		if cfg["total_valuation"] != "299985" || cfg["price_per_share"] != "199.99" || cfg["currency_code"] != "EUR" {
			t.Errorf("config: %v", cfg)
		}
		if cfg["max_shares_per_investor"] != "50" {
			t.Errorf("per-investor cap not stored or not read back: %v", cfg["max_shares_per_investor"])
		}
		if re["address"] == nil {
			t.Errorf("manager should see the address")
		}
	})

	// The asset was born a draft, which is the rule since the publication point.
	// Everything below that reads it as an investor would — the public detail,
	// the guards that only apply to a live offer — needs it published first, and
	// publishing is what binds it to a token.
	t.Run("manager publishes, and that is what mints the token", func(t *testing.T) {
		before := deployer.calls

		code, body := do("POST", "/assets/real-estates/"+itoa(id)+"/publish", mgr, "")
		t.Logf("%d %s", code, body)
		if code != http.StatusOK {
			t.Fatalf("publish: want 200 got %d: %s", code, body)
		}

		var re map[string]any
		json.Unmarshal([]byte(body), &re)
		if re["active"] != true || re["status"] != "published" {
			t.Errorf("publish left the asset invisible: %v %v", re["active"], re["status"])
		}

		// Publication must reach the chain exactly once, and with the identity
		// the code derives from the asset — that naming is what makes a
		// redeployment idempotent and what token_name_unique protects.
		if got := deployer.calls - before; got != 1 {
			t.Fatalf("deployer called %d time(s); want exactly 1", got)
		}
		if want := "Tooken Villa Belair #" + itoa(id); deployer.gotReq.TokenName != want {
			t.Errorf("token name = %q; want %q", deployer.gotReq.TokenName, want)
		}
		if want := "TKN" + itoa(id); deployer.gotReq.Symbol != want {
			t.Errorf("symbol = %q; want %q", deployer.gotReq.Symbol, want)
		}
		if want := "re-" + itoa(id); deployer.gotSalt != want {
			t.Errorf("salt = %q; want %q", deployer.gotSalt, want)
		}
		// Both ceilings are read from the stored asset, not from the request
		// that created it: publication is a separate call.
		if deployer.gotReq.TotalShares != "1500" || deployer.gotReq.MaxSharesPerInvestor != "50" {
			t.Errorf("ceilings sent to the deployer = %q / %q; want 1500 / 50",
				deployer.gotReq.TotalShares, deployer.gotReq.MaxSharesPerInvestor)
		}

		// The asset carries the token the deployer wrote, and the trigger on
		// token_id has derived the address the public will be shown.
		var tokenID sql.NullInt64
		var contractAddr sql.NullString
		if err := db.QueryRow(`SELECT token_id, contract_address FROM ass.real_estate WHERE id = $1`, id).
			Scan(&tokenID, &contractAddr); err != nil {
			t.Fatalf("reading the published asset: %v", err)
		}
		if !tokenID.Valid {
			t.Errorf("a published asset carries no token")
		}
		if !contractAddr.Valid {
			t.Errorf("a published asset carries no contract address")
		}
	})

	t.Run("public detail hides the address", func(t *testing.T) {
		code, body := do("GET", "/assets/real-estates/"+itoa(id), "", "")
		t.Logf("%d %s", code, body)
		if code != 200 {
			t.Fatalf("want 200 got %d", code)
		}
		if bytes.Contains([]byte(body), []byte("rue de la Gare")) {
			t.Errorf("address leaked to anonymous")
		}
		if !bytes.Contains([]byte(body), []byte(`"city":"Luxembourg"`)) {
			t.Errorf("coarse location missing")
		}
	})

	t.Run("invalid payloads", func(t *testing.T) {
		cases := map[string]string{
			"fractional shares": `{"title":"x","address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"},"configuration":{"total_shares":"10.5","price_per_share":"1"}}`,
			"zero price":        `{"title":"x","address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"},"configuration":{"total_shares":"10","price_per_share":"0"}}`,
			// A price used to be accepted alone and stored as EUR, a currency
			// the manager never chose and had no reason to double-check.
			"price without currency": `{"title":"x","address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"},"configuration":{"total_shares":"10","price_per_share":"1"}}`,
			// A yield with no rhythm cannot be compared to another offer.
			"yield without a rhythm": `{"title":"x","address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"},"configuration":{"total_shares":"10","price_per_share":"1","currency_code":"EUR","yield":"4"}}`,
			"bad country":            `{"title":"x","address":{"street":"a","postal_code":"b","city":"c","country_code":"LUX"}}`,
			"half coordinates":       `{"title":"x","address":{"street":"a","postal_code":"b","city":"c","country_code":"LU","latitude":"49.1"}}`,
			"two covers":             `{"title":"x","address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"},"media":[{"url":"a","is_cover":true},{"url":"b","is_cover":true}]}`,
			"unknown estate type":    `{"title":"x","estate_type_id":999,"address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"}}`,
			"empty title":            `{"title":"   ","address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"}}`,
			"no estate type":         `{"title":"x","address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"}}`,
			// A token represents a stake in an issuing vehicle (decision A1),
			// so an asset naming none describes shares of nothing. NOT NULL in
			// the table since 000016; refused here so the caller reads the
			// field name rather than a constraint violation.
			"no issuer":      `{"title":"x","estate_type_id":1,"address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"}}`,
			"unknown issuer": `{"title":"x","estate_type_id":1,"issuer_id":999999,"address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"}}`,
			"title over 255": `{"title":"` + strings.Repeat("A", 256) + `","estate_type_id":1,"address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"}}`,
		}
		for name, p := range cases {
			code, body := do("POST", "/assets/real-estates", mgr, p)
			t.Logf("%-18s -> %d %s", name, code, body)
			if code != http.StatusBadRequest {
				t.Errorf("%s: want 400 got %d", name, code)
			}
		}
	})

	// The per-investor cap: optional on a draft, an exact whole number between
	// 1 and total_shares when given. Every refusal is a 400 decided before the
	// database: constraint I10 would otherwise surface as a 500.
	t.Run("per-investor cap", func(t *testing.T) {
		title := "Cap case " + itoa(id)
		withCap := func(value string) string {
			return strings.NewReplacer(
				`"title": "Villa Belair"`, `"title": "`+title+`"`,
				`"max_shares_per_investor":"50"`, value,
			).Replace(payload)
		}
		rowsTitled := func(t *testing.T) int {
			t.Helper()
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM ass.real_estate WHERE title = $1`, title).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}

		t.Run("an impossible value is refused before anything is written", func(t *testing.T) {
			before := rowsTitled(t)
			for _, v := range []string{"0", "-1", "1.5", "abc", "1501"} {
				code, body := do("POST", "/assets/real-estates", mgr, withCap(`"max_shares_per_investor":"`+v+`"`))
				if code != http.StatusBadRequest || !strings.Contains(body, "max_shares_per_investor") {
					t.Errorf("%q: want 400 naming the cap, got %d: %s", v, code, body)
				}
			}
			if after := rowsTitled(t); after != before {
				t.Errorf("a refused create left %d row(s) behind", after-before)
			}
		})

		var capID int
		t.Run("a cap equal to the total is accepted", func(t *testing.T) {
			code, body := do("POST", "/assets/real-estates", mgr, withCap(`"max_shares_per_investor":"1500"`))
			if code != http.StatusCreated {
				t.Fatalf("want 201 got %d: %s", code, body)
			}
			var re map[string]any
			json.Unmarshal([]byte(body), &re)
			capID = int(re["id"].(float64))
			if got := re["configuration"].(map[string]any)["max_shares_per_investor"]; got != "1500" {
				t.Errorf("cap read back as %v; want 1500", got)
			}
		})

		t.Run("a draft can drop its cap", func(t *testing.T) {
			if capID == 0 {
				t.Skip("no draft to patch")
			}
			code, body := do("PATCH", "/assets/real-estates/"+itoa(capID), mgr, `{"configuration":{"max_shares_per_investor":""}}`)
			if code != http.StatusOK {
				t.Fatalf("want 200 got %d: %s", code, body)
			}
			var re map[string]any
			json.Unmarshal([]byte(body), &re)
			if got, present := re["configuration"].(map[string]any)["max_shares_per_investor"]; present {
				t.Errorf("cap still exposed after removal: %v", got)
			}
			var stored sql.NullString
			if err := db.QueryRow(`SELECT max_shares_per_investor::text FROM ass.real_estate_shares_config WHERE real_estate_id = $1`, capID).
				Scan(&stored); err != nil {
				t.Fatal(err)
			}
			if stored.Valid {
				t.Errorf("cap still stored: %s", stored.String)
			}

			// And without it the draft can no longer be published.
			before := deployer.calls
			code, body = do("POST", "/assets/real-estates/"+itoa(capID)+"/publish", mgr, "")
			if code != http.StatusConflict || !strings.Contains(body, "configuration.max_shares_per_investor") {
				t.Errorf("publishing without a cap: want 409 naming it, got %d: %s", code, body)
			}
			if deployer.calls != before {
				t.Errorf("a refused publication reached the deployer")
			}
		})
	})

	// The whole point of a PATCH: an editor that shows one section must not
	// erase the sections it never displayed.
	//
	// The field being changed is imageurl rather than the title: the asset was
	// tokenised by the publication above, and a deployed token freezes the title
	// it was named after. What is under test here is the merge, and any editable
	// field proves it just as well.
	t.Run("patch keeps what it does not mention", func(t *testing.T) {
		p := `{"imageurl":"https://x/cover-v2.jpg","configuration":{"price_per_share":"250"}}`
		code, body := do("PATCH", "/assets/real-estates/"+itoa(id), mgr, p)
		t.Logf("%d %s", code, body)
		if code != 200 {
			t.Fatalf("want 200 got %d", code)
		}

		var re map[string]any
		json.Unmarshal([]byte(body), &re)

		if re["imageurl"] != "https://x/cover-v2.jpg" {
			t.Errorf("imageurl not applied: %v", re["imageurl"])
		}
		if re["title"] != "Villa Belair" {
			t.Errorf("title changed by a patch that never mentioned it: %v", re["title"])
		}

		cfg := re["configuration"].(map[string]any)
		if cfg["price_per_share"] != "250" {
			t.Errorf("price not applied: %v", cfg["price_per_share"])
		}
		// Untouched, and the derived valuation follows the new price.
		if cfg["total_shares"] != "1500" {
			t.Errorf("total_shares lost by the patch: %v", cfg["total_shares"])
		}
		if cfg["total_valuation"] != "375000" {
			t.Errorf("valuation not recomputed: %v", cfg["total_valuation"])
		}
		if cfg["currency_code"] != "EUR" {
			t.Errorf("currency lost by the patch: %v", cfg["currency_code"])
		}
		if cfg["max_shares_per_investor"] != "50" {
			t.Errorf("per-investor cap lost by the patch: %v", cfg["max_shares_per_investor"])
		}

		if re["specification"] == nil {
			t.Errorf("specification erased by a patch that never mentioned it")
		}
		if re["media"] == nil || len(re["media"].([]any)) != 2 {
			t.Errorf("gallery erased by a patch that never mentioned it: %v", re["media"])
		}
		if re["address"].(map[string]any)["street"] != "12 rue de la Gare" {
			t.Errorf("address erased by a patch that never mentioned it: %v", re["address"])
		}
		if re["description"] != "Nice" {
			t.Errorf("description erased by a patch that never mentioned it: %v", re["description"])
		}
	})

	// A patch touching one address field must not blank the others.
	t.Run("patch merges inside a section", func(t *testing.T) {
		code, body := do("PATCH", "/assets/real-estates/"+itoa(id), mgr, `{"address":{"city":"Esch"}}`)
		if code != 200 {
			t.Fatalf("want 200 got %d: %s", code, body)
		}

		var re map[string]any
		json.Unmarshal([]byte(body), &re)
		addr := re["address"].(map[string]any)

		if addr["city"] != "Esch" {
			t.Errorf("city not applied: %v", addr["city"])
		}
		if addr["street"] != "12 rue de la Gare" || addr["postal_code"] != "L-1611" {
			t.Errorf("sibling fields lost: %v", addr)
		}
		if addr["latitude"] != "49.611622" {
			t.Errorf("coordinates lost: %v", addr["latitude"])
		}
	})

	// Clearing has to stay possible, otherwise a value entered by mistake could
	// never be removed. An empty string is the way to say it.
	t.Run("empty string clears an optional value", func(t *testing.T) {
		code, body := do("PATCH", "/assets/real-estates/"+itoa(id), mgr,
			`{"specification":{"energy_class":""}}`)
		if code != 200 {
			t.Fatalf("want 200 got %d: %s", code, body)
		}

		var re map[string]any
		json.Unmarshal([]byte(body), &re)
		spec, _ := re["specification"].(map[string]any)
		if spec != nil && spec["energy_class"] != nil {
			t.Errorf("energy class not cleared: %v", spec["energy_class"])
		}
		if re["title"] != "Villa Belair" {
			t.Errorf("title lost: %v", re["title"])
		}
	})

	// The counterpart of that freedom: what a published asset promises to an
	// investor cannot be taken away by a patch. Antony's arbitration was to
	// refuse rather than silently unpublish — an asset can be mid-fundraising,
	// and pulling it off the site over a mistyped field is worse than asking
	// for the field back.
	t.Run("a published asset cannot lose what investors rely on", func(t *testing.T) {
		for _, patch := range []string{
			`{"description":""}`,
			`{"configuration":{"yield":""}}`,
			`{"configuration":{"max_shares_per_investor":""}}`,
		} {
			code, body := do("PATCH", "/assets/real-estates/"+itoa(id), mgr, patch)
			if code != http.StatusConflict {
				t.Errorf("%s: want 409 got %d: %s", patch, code, body)
			}
		}
	})

	// The merged asset is validated as a whole: a patch cannot slip the asset
	// into a state a create would have refused.
	t.Run("patch validates the merged result", func(t *testing.T) {
		code, body := do("PATCH", "/assets/real-estates/"+itoa(id), mgr, `{"configuration":{"total_shares":"10.5"}}`)
		t.Logf("%d %s", code, body)
		if code != http.StatusBadRequest {
			t.Errorf("want 400 got %d", code)
		}

		code, body = do("PATCH", "/assets/real-estates/"+itoa(id), mgr, `{"address":{"country_code":"LUX"}}`)
		t.Logf("%d %s", code, body)
		if code != http.StatusBadRequest {
			t.Errorf("want 400 got %d", code)
		}
	})

	t.Run("patch replaces the gallery as a whole", func(t *testing.T) {
		code, body := do("PATCH", "/assets/real-estates/"+itoa(id), mgr, `{"media":[{"url":"https://x/only.jpg"}]}`)
		if code != 200 {
			t.Fatalf("want 200 got %d: %s", code, body)
		}

		var re map[string]any
		json.Unmarshal([]byte(body), &re)
		media := re["media"].([]any)
		if len(media) != 1 || media[0].(map[string]any)["url"] != "https://x/only.jpg" {
			t.Errorf("gallery not replaced: %v", media)
		}
	})

	// The asset built above is published and bound to a token now, and a
	// tokenized asset cannot be deleted — that refusal is exercised on its own
	// fixture in "guards on a tokenized asset". What this case is about is the
	// ordinary lifecycle of an asset nothing depends on yet, so it works on a
	// draft of its own.
	var deletedID int
	t.Run("delete then 404", func(t *testing.T) {
		code, body := do("POST", "/assets/real-estates", mgr, payload)
		if code != http.StatusCreated {
			t.Fatalf("creating the asset to delete: want 201 got %d: %s", code, body)
		}
		var created map[string]any
		json.Unmarshal([]byte(body), &created)
		deletedID = int(created["id"].(float64))

		code, body = do("DELETE", "/assets/real-estates/"+itoa(deletedID), mgr, "")
		t.Logf("delete %d %s", code, body)
		if code != http.StatusNoContent {
			t.Fatalf("want 204 got %d", code)
		}
		code, _ = do("GET", "/assets/real-estates/"+itoa(deletedID), mgr, "")
		if code != http.StatusNotFound {
			t.Errorf("deleted asset still readable by a manager: %d", code)
		}
		code, _ = do("DELETE", "/assets/real-estates/"+itoa(deletedID), mgr, "")
		if code != http.StatusNotFound {
			t.Errorf("second delete: want 404 got %d", code)
		}
		code, _ = do("PATCH", "/assets/real-estates/"+itoa(deletedID), mgr, payload)
		if code != http.StatusNotFound {
			t.Errorf("patch of a deleted asset: want 404 got %d", code)
		}
	})

	// Fixtures must never fail silently: a rejected INSERT would leave the guard
	// with nothing to guard, and the assertion below would pass for the wrong
	// reason.
	mustExec := func(t *testing.T, query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatalf("fixture failed: %v", err)
		}
	}
	mustScanID := func(t *testing.T, query string, args ...any) int {
		t.Helper()
		var id int
		if err := db.QueryRow(query, args...).Scan(&id); err != nil {
			t.Fatalf("fixture failed: %v", err)
		}
		return id
	}

	t.Run("guards on a tokenized asset", func(t *testing.T) {
		// The asset comes first, then the token, then the binding — the order the
		// publication path follows. It stays a draft until the token is bound,
		// because 000021 refuses a published asset with nothing behind it; the
		// binding and the publication therefore land in the same statement.
		//
		// defineTokenName builds "Tooken <title> #<id>" and defineSymbol builds
		// "TKN<id>", both keyed on the asset identifier, so a fixture shaped the
		// same way is unique for free and looks like what production writes.
		//
		// That matters here: token_name is the idempotency key of CreateToken,
		// and blk.token carries token_name_unique to back it. A fixture with a
		// fixed name collided on the second run against a constraint no migration
		// creates.
		assetID := mustScanID(t, `INSERT INTO ass.real_estate (title, estate_type, issuer_id, status_id)
		    VALUES ('Tokenized guard', 1, 1, 1) RETURNING id`)
		tokenID := mustScanID(t, `INSERT INTO blk.token (address, token_name, symbol, nb_decimal)
		    VALUES ('0x' || lpad(md5(random()::text), 40, '0'),
		            'Tooken Tokenized guard #' || $1, 'TKN' || $1, 0) RETURNING id`, assetID)
		mustExec(t, `UPDATE ass.real_estate SET token_id = $1, status_id = 3 WHERE id = $2`, tokenID, assetID)
		mustExec(t, `INSERT INTO ass.real_estate_shares_config (real_estate_id, total_shares, price_per_share, max_shares_per_investor) VALUES ($1, 1000, 10, 50)`, assetID)

		// The cap is the MaxBalance setting of the deployed token: changing it
		// here alone would leave the database promising what the chain refuses.
		for _, p := range []string{
			`{"configuration":{"max_shares_per_investor":"60"}}`,
			`{"configuration":{"max_shares_per_investor":""}}`,
		} {
			code, body := do("PATCH", "/assets/real-estates/"+itoa(assetID), mgr, p)
			t.Logf("%s on tokenized -> %d %s", p, code, body)
			if code != http.StatusConflict || !strings.Contains(body, "max_shares_per_investor") {
				t.Errorf("%s: want 409 naming the cap, got %d: %s", p, code, body)
			}
		}
		// Sending the stored value back is no change, and must not be refused.
		code, body := do("PATCH", "/assets/real-estates/"+itoa(assetID), mgr, `{"configuration":{"max_shares_per_investor":"50"}}`)
		t.Logf("same cap on tokenized -> %d %s", code, body)
		if code != http.StatusOK {
			t.Errorf("re-sending the stored cap: want 200 got %d: %s", code, body)
		}

		p := `{"configuration":{"total_shares":"500"}}`
		code, body = do("PATCH", "/assets/real-estates/"+itoa(assetID), mgr, p)
		t.Logf("shrink shares on tokenized -> %d %s", code, body)
		if code != http.StatusConflict {
			t.Errorf("want 409 got %d", code)
		}

		code, body = do("DELETE", "/assets/real-estates/"+itoa(assetID), mgr, "")
		t.Logf("delete tokenized -> %d %s", code, body)
		if code != http.StatusConflict {
			t.Errorf("want 409 got %d", code)
		}

		// The title is what defineTokenName wrote into the deployed contract, so
		// renaming the asset would make the site and the chain disagree about the
		// same security.
		code, body = do("PATCH", "/assets/real-estates/"+itoa(assetID), mgr, `{"title":"Renamed after deployment"}`)
		t.Logf("rename tokenized -> %d %s", code, body)
		if code != http.StatusConflict {
			t.Errorf("renaming a tokenized asset: want 409 got %d: %s", code, body)
		}

		// Re-sending the stored title changes nothing, and a guard that reads the
		// presence of the field rather than the result would refuse it — which is
		// what a client sending the whole asset back would hit.
		code, body = do("PATCH", "/assets/real-estates/"+itoa(assetID), mgr, `{"title":"  Tokenized guard  "}`)
		t.Logf("same title on tokenized -> %d %s", code, body)
		if code != http.StatusOK {
			t.Errorf("re-sending the stored title: want 200 got %d: %s", code, body)
		}
	})

	// A share already reserved by an order is a commitment: the asset can grow,
	// but it cannot shrink under what investors were promised.
	t.Run("total shares cannot fall under the reserved ones", func(t *testing.T) {
		// A draft, and it has to stay one. The rule under test is the reserved
		// branch of checkSharesConfigChange, which only runs when the asset is
		// not tokenized: a token would refuse every change to total_shares,
		// including the growth this test requires to be allowed. And since
		// 000021, a published asset cannot be left without one.
		assetID := mustScanID(t, `INSERT INTO ass.real_estate (title, description, imageurl, estate_type, issuer_id, status_id)
		    VALUES ('Reserved guard', 'A guard', 'https://x/g.jpg', 1, 1, 1) RETURNING id`)
		mustExec(t, `INSERT INTO ass.real_estate_shares_config (real_estate_id, total_shares, price_per_share, yield) VALUES ($1, 1000, 10, 4)`, assetID)
		// status 2 = AWAITING_PAYMENT, the reservation proper: it carries
		// counts_as_reserved, and since 000028 it must be priced and dated (I3,
		// I4). A complete order is written rather than one in a status that
		// happens to reserve without amounts: that would lean on a gap of the
		// schema, not on its intent. 400 × 10 = 4000.00, no fee.
		//
		// The reference is derived from the asset so the suite can run twice on
		// the same database: order_reference is unique. user_id names the
		// investor seeded at the top of the suite: the column is NOT NULL and
		// points at usr.users, so an order without a buyer cannot be written.
		mustExec(t, `INSERT INTO iss.issuance_orders
		        (user_id, asset_id, quantity, status_id, order_reference,
		         unit_price, currency_code, gross_amount, fee_amount, amount_due, reservation_expires_at)
		    VALUES (2, $1, 400, 2, $2, 10, 'EUR', 4000.00, 0.00, 4000.00, now() + interval '15 minutes')`,
			assetID, "ORD-RESERVED-"+itoa(assetID))

		base := `{"configuration":{"total_shares":"%s"}}`

		code, body := do("PATCH", "/assets/real-estates/"+itoa(assetID), mgr, fmt.Sprintf(base, "300"))
		t.Logf("shrink under reserved -> %d %s", code, body)
		if code != http.StatusConflict {
			t.Errorf("want 409 got %d", code)
		}

		code, body = do("PATCH", "/assets/real-estates/"+itoa(assetID), mgr, fmt.Sprintf(base, "2000"))
		t.Logf("grow above reserved -> %d %s", code, body)
		if code != http.StatusOK {
			t.Errorf("growing the offer must stay allowed, got %d", code)
		}
	})

	// Everything below reproduces what the production table used to reject with
	// a 500, before migration 000012 aligned it with the contract.
	t.Run("the shape the contract promises is the shape the table has", func(t *testing.T) {
		t.Run("an asset without description or image is created", func(t *testing.T) {
			p := `{"title":"Bare asset","estate_type_id":1, "issuer_id":1,"address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"}}`
			code, body := do("POST", "/assets/real-estates", mgr, p)
			if code != http.StatusCreated {
				t.Errorf("want 201 got %d: %s", code, body)
			}
		})

		t.Run("a title of 200 characters is accepted", func(t *testing.T) {
			p := `{"title":"` + strings.Repeat("A", 200) + `","estate_type_id":1, "issuer_id":1,"address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"}}`
			code, body := do("POST", "/assets/real-estates", mgr, p)
			if code != http.StatusCreated {
				t.Errorf("want 201 got %d: %s", code, body)
			}
		})

		// Without the foreign key this was stored as-is, which is worse than a
		// 500: the registry ends up pointing at a type that does not exist.
		t.Run("an unknown estate type is refused by the database too", func(t *testing.T) {
			var stored int
			err := db.QueryRow(`INSERT INTO ass.real_estate (title, estate_type, issuer_id, status_id)
			    VALUES ('Ghost type', 999999, 1, 3) RETURNING id`).Scan(&stored)
			if err == nil {
				t.Errorf("row %d was stored with a type that does not exist", stored)
			}
		})

		// A registry compares instants. Two rows written from servers on
		// different offsets are not comparable if the zone is dropped.
		t.Run("every date of the table carries its zone", func(t *testing.T) {
			rows, err := db.Query(`
			    SELECT column_name, data_type
			    FROM information_schema.columns
			    WHERE table_schema = 'ass' AND table_name = 'real_estate'
			      AND data_type LIKE 'timestamp%'`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			for rows.Next() {
				var name, kind string
				if err := rows.Scan(&name, &kind); err != nil {
					t.Fatal(err)
				}
				if kind != "timestamp with time zone" {
					t.Errorf("%s is %q, want timestamp with time zone", name, kind)
				}
			}
		})
	})

	// An explicit id does not advance the identity sequence, so seeding rows or
	// restoring a dump leaves the next generated id pointing at a row that
	// already exists. This is what migration 000013 repairs.
	t.Run("a sequence left behind by explicit ids", func(t *testing.T) {
		// Exactly the state a seeded table is in: rows carry ids 1..N while the
		// sequence never moved, so the next generated id is one that exists.
		// A draft, because what matters is the id, not the status — and a
		// published row would need a token since 000021.
		mustExec(t, `INSERT INTO ass.real_estate (id, title, estate_type, issuer_id, status_id)
		    VALUES (1, 'Seeded with its id', 1, 1, 1)
		    ON CONFLICT (id) DO NOTHING`)
		mustExec(t, `SELECT setval(pg_get_serial_sequence('ass.real_estate', 'id'), 1, false)`)

		payload := `{"title":"After the gap","estate_type_id":1, "issuer_id":1, "address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"}}`

		// The caller sent no id, so this must not come back as a 409 telling him
		// a value of his is already taken.
		code, body := do("POST", "/assets/real-estates", mgr, payload)
		if code != http.StatusInternalServerError {
			t.Errorf("want 500 got %d: %s", code, body)
		}
		if strings.Contains(body, "already used") {
			t.Errorf("a sequence gap must not be blamed on the payload: %s", body)
		}

		migration, err := os.ReadFile("../../../tools/db/migrations/000013_resync_identity_sequences.up.sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(migration)); err != nil {
			t.Fatalf("migration 000013 failed: %v", err)
		}

		if code, body := do("POST", "/assets/real-estates", mgr, payload); code != http.StatusCreated {
			t.Errorf("want 201 after the repair, got %d: %s", code, body)
		}
	})

	t.Run("draft is invisible to the public", func(t *testing.T) {
		draftID := mustScanID(t, `INSERT INTO ass.real_estate (title, estate_type, issuer_id, status_id) VALUES ('Secret draft', 1, 1, 1) RETURNING id`)

		code, _ := do("GET", "/assets/real-estates/"+itoa(draftID), "", "")
		if code != http.StatusNotFound {
			t.Errorf("anonymous sees a draft: %d", code)
		}
		code, _ = do("GET", "/assets/real-estates/"+itoa(draftID), usr, "")
		if code != http.StatusNotFound {
			t.Errorf("plain user sees a draft: %d", code)
		}
		code, body := do("GET", "/assets/real-estates/"+itoa(draftID), mgr, "")
		if code != http.StatusOK {
			t.Errorf("manager cannot see a draft: %d %s", code, body)
		}

		_, listAnon := do("GET", "/assets/real-estates/active", "", "")
		_, listMgr := do("GET", "/assets/real-estates/active", mgr, "")
		if bytes.Contains([]byte(listAnon), []byte("Secret draft")) {
			t.Errorf("draft leaked in the public listing")
		}
		if !bytes.Contains([]byte(listMgr), []byte("Secret draft")) {
			t.Errorf("draft missing from the manager listing")
		}
		// Matching on the id, not on the title: the database is not wiped
		// between runs, so an identical title from a previous run would make
		// this assertion fail on a perfectly correct listing.
		var listed []map[string]any
		json.Unmarshal([]byte(listMgr), &listed)
		for _, e := range listed {
			if n, ok := e["id"].(float64); ok && int(n) == deletedID {
				t.Errorf("deleted asset still listed: %v", e)
			}
		}
	})

	// A patch merges onto the stored configuration, so an asset that already
	// has a currency keeps it. One that has no configuration at all is really
	// creating it, and must name the currency like a create would.
	t.Run("a patch creating a configuration must name the currency", func(t *testing.T) {
		bareID := mustScanID(t, `
		    INSERT INTO ass.real_estate (title, estate_type, issuer_id, status_id)
		    VALUES ('No configuration yet', 1, 1, 1) RETURNING id`)

		code, body := do("PATCH", "/assets/real-estates/"+itoa(bareID), mgr,
			`{"configuration":{"total_shares":"100","price_per_share":"5","payment_frequency":1,"payment_frequency_type_id":1}}`)
		if code != http.StatusBadRequest {
			t.Fatalf("want 400 got %d: %s", code, body)
		}
		if !strings.Contains(body, "currency_code") {
			t.Errorf("the missing field is not named: %s", body)
		}

		code, body = do("PATCH", "/assets/real-estates/"+itoa(bareID), mgr,
			`{"configuration":{"total_shares":"100","price_per_share":"5","currency_code":"chf",
			  "payment_frequency":1,"payment_frequency_type_id":1}}`)
		if code != http.StatusOK {
			t.Fatalf("want 200 got %d: %s", code, body)
		}
		if !strings.Contains(body, `"currency_code":"CHF"`) {
			t.Errorf("the chosen currency was not kept: %s", body)
		}
	})

	// The lifecycle Antony arbitrated: a stub is born as a draft, it becomes
	// visible only once it carries what an investor needs to decide, and the
	// button that makes it visible says exactly what is missing when it cannot.
	t.Run("publication", func(t *testing.T) {
		stub := `{"title":"Half filled","estate_type_id":1,"issuer_id":1,
		  "address":{"street":"a","postal_code":"b","city":"c","country_code":"LU"}}`

		code, body := do("POST", "/assets/real-estates", mgr, stub)
		if code != http.StatusCreated {
			t.Fatalf("want 201 got %d: %s", code, body)
		}

		var draft map[string]any
		json.Unmarshal([]byte(body), &draft)
		draftID := int(draft["id"].(float64))

		t.Run("an incomplete asset is born a draft", func(t *testing.T) {
			if draft["status"] != "draft" {
				t.Errorf("want draft got %v", draft["status"])
			}
			if draft["active"] != false {
				t.Errorf("an incomplete asset is active: %v", draft["active"])
			}
			if draft["published_at"] != nil {
				t.Errorf("a draft carries a publication date: %v", draft["published_at"])
			}
			if code, _ := do("GET", "/assets/real-estates/"+itoa(draftID), "", ""); code != http.StatusNotFound {
				t.Errorf("a draft is visible to the public: %d", code)
			}
		})

		// The counterpart of the freeze a token puts on the title: nothing is
		// engraved yet, so a stub can be renamed as many times as its author
		// wants. Without this, a guard that forgot to look at the token would
		// lock the most ordinary edit there is.
		t.Run("a draft can still be renamed", func(t *testing.T) {
			code, body := do("PATCH", "/assets/real-estates/"+itoa(draftID), mgr, `{"title":"Half filled v2"}`)
			if code != http.StatusOK {
				t.Fatalf("renaming a draft: want 200 got %d: %s", code, body)
			}

			var re map[string]any
			json.Unmarshal([]byte(body), &re)
			if re["title"] != "Half filled v2" {
				t.Errorf("rename not applied: %v", re["title"])
			}

			// Put the stub back under the name the rest of the block expects.
			if code, body := do("PATCH", "/assets/real-estates/"+itoa(draftID), mgr, `{"title":"Half filled"}`); code != http.StatusOK {
				t.Fatalf("restoring the title: want 200 got %d: %s", code, body)
			}
		})

		t.Run("publishing names everything that is missing", func(t *testing.T) {
			before := deployer.calls

			code, body := do("POST", "/assets/real-estates/"+itoa(draftID)+"/publish", mgr, "")
			if code != http.StatusConflict {
				t.Fatalf("want 409 got %d: %s", code, body)
			}
			var response server.APIResponse
			if err := json.Unmarshal([]byte(body), &response); err != nil {
				t.Fatal(err)
			}
			if response.MissingFields == nil || len(*response.MissingFields) != 9 {
				t.Fatalf("want nine structured missing fields, got %s", body)
			}
			// issuer_id is absent from this list on purpose: since migration
			// 000016 an asset cannot be created without one, so it can no
			// longer be among the things a draft is still missing.
			for _, field := range []string{
				"description", "media",
				"configuration.total_shares", "configuration.price_per_share",
				"configuration.currency_code", "configuration.yield",
				"configuration.payment_frequency", "configuration.payment_frequency_type_id",
				"configuration.max_shares_per_investor",
			} {
				if !strings.Contains(body, field) {
					t.Errorf("%s is required but not named: %s", field, body)
				}
			}

			// The requirements are checked before anything is deployed. A
			// refusal that had already reached the chain would leave a token
			// behind that no asset points at, and would have cost gas to
			// produce nothing.
			if got := deployer.calls - before; got != 0 {
				t.Errorf("a refused publication deployed %d token(s)", got)
			}
		})

		t.Run("only a manager can publish", func(t *testing.T) {
			if code, _ := do("POST", "/assets/real-estates/"+itoa(draftID)+"/publish", "", ""); code != http.StatusUnauthorized {
				t.Errorf("anonymous: want 401 got %d", code)
			}
			if code, _ := do("POST", "/assets/real-estates/"+itoa(draftID)+"/publish", usr, ""); code != http.StatusForbidden {
				t.Errorf("plain user: want 403 got %d", code)
			}
		})

		t.Run("completed then published", func(t *testing.T) {
			complete := `{"description":"Now browsable","issuer_id":1,
			  "media":[{"url":"https://x/h.jpg","is_cover":true}],
			  "configuration":{"total_shares":"800","price_per_share":"125","currency_code":"EUR","yield":"3.9",
			    "payment_frequency":4,"payment_frequency_type_id":1,"max_shares_per_investor":"40"}}`

			code, body := do("PATCH", "/assets/real-estates/"+itoa(draftID), mgr, complete)
			if code != http.StatusOK {
				t.Fatalf("patch: want 200 got %d: %s", code, body)
			}

			// Completing does not publish on its own: making an asset visible
			// stays an explicit decision.
			var patched map[string]any
			json.Unmarshal([]byte(body), &patched)
			if patched["status"] != "draft" {
				t.Errorf("a patch published the asset by itself: %v", patched["status"])
			}

			code, body = do("POST", "/assets/real-estates/"+itoa(draftID)+"/publish", mgr, "")
			if code != http.StatusOK {
				t.Fatalf("publish: want 200 got %d: %s", code, body)
			}
			// The cap came in through a patch: it must reach the token as the
			// stored asset holds it.
			if deployer.gotReq.TotalShares != "800" || deployer.gotReq.MaxSharesPerInvestor != "40" {
				t.Errorf("ceilings sent to the deployer = %q / %q; want 800 / 40",
					deployer.gotReq.TotalShares, deployer.gotReq.MaxSharesPerInvestor)
			}

			var published map[string]any
			json.Unmarshal([]byte(body), &published)
			if published["status"] != "published" || published["active"] != true {
				t.Errorf("not published: %v", body)
			}
			if published["published_at"] == nil {
				t.Errorf("no publication date: %s", body)
			}

			if code, _ := do("GET", "/assets/real-estates/"+itoa(draftID), "", ""); code != http.StatusOK {
				t.Errorf("a published asset stays hidden from the public: %d", code)
			}

			// Two managers clicking the same button must not produce a failure,
			// and the date of the first publication is the one that counts.
			beforeRepublish := deployer.calls
			code, body = do("POST", "/assets/real-estates/"+itoa(draftID)+"/publish", mgr, "")
			if code != http.StatusOK {
				t.Fatalf("republish: want 200 got %d: %s", code, body)
			}
			var again map[string]any
			json.Unmarshal([]byte(body), &again)
			if again["published_at"] != published["published_at"] {
				t.Errorf("publication date moved: %v then %v", published["published_at"], again["published_at"])
			}
			// And it must not deploy a second token: the asset already has one,
			// so the chain is not touched again. Two tokens for one asset would
			// split the holders of the same building across two registries.
			if got := deployer.calls - beforeRepublish; got != 0 {
				t.Errorf("republishing deployed %d extra token(s)", got)
			}
		})

		// This used to guard the opposite case: an asset published before these
		// requirements existed had to stay editable, or no patch could ever
		// complete it. 000021 removed that state instead — active now implies a
		// token — so the situation it protected can no longer arise, and the
		// rule that replaced it is what deserves a guard.
		//
		// It is checked through a direct UPDATE on purpose: the invariant lives
		// in the schema, not in a service, so it must hold even for a writer
		// that never goes through the API.
		t.Run("a published asset cannot exist without a token", func(t *testing.T) {
			draftID := mustScanID(t, `
			    INSERT INTO ass.real_estate (title, estate_type, issuer_id, status_id)
			    VALUES ('Nothing behind it', 1, 1, 1) RETURNING id`)

			_, err := db.Exec(`UPDATE ass.real_estate SET status_id = 3 WHERE id = $1`, draftID)
			if err == nil {
				t.Fatal("an asset went on sale with no token behind it: real_estate_active_requires_token_ck is not doing its job")
			}
			if !strings.Contains(err.Error(), "real_estate_active_requires_token_ck") {
				t.Fatalf("want the invariant to reject the publication, got: %v", err)
			}
		})

		t.Run("a deleted asset cannot be published", func(t *testing.T) {
			goneID := mustScanID(t, `
			    INSERT INTO ass.real_estate (title, estate_type, issuer_id, status_id, deleted_at)
			    VALUES ('Gone', 1, 1, 7, now()) RETURNING id`)

			code, _ := do("POST", "/assets/real-estates/"+itoa(goneID)+"/publish", mgr, "")
			if code != http.StatusNotFound {
				t.Errorf("want 404 got %d", code)
			}
			code, _ = do("POST", "/assets/real-estates/999999/publish", mgr, "")
			if code != http.StatusNotFound {
				t.Errorf("unknown id: want 404 got %d", code)
			}
		})
	})

	// Opening the fundraising is the only way into the one status that will
	// accept orders. Every case starts from an asset that went through the
	// real publication path, so the token it carries is bound the way production
	// binds it; only the states the API cannot reach yet (funded, closed, a
	// suspended issuer) are forced in SQL.
	t.Run("fundraising", func(t *testing.T) {
		adm, _ := authUtils.GenerateJWT(1, "m@t.lu", authUtils.RoleAdmin)

		// The issuer is identifiable and active, like vehicle 1. A dedicated one
		// lets the suspended case change its status without touching the vehicle
		// every other case relies on.
		const suspendableIssuer = 1002
		mustExec(t, `
		    INSERT INTO ass.issuer (id, name, legal_form, registration_number, wallet_address, status_id)
		    VALUES ($1, 'Tooken RE Suspendable', 'SA', 'B999998', '0x2222222222222222222222222222222222222222', 2)
		    ON CONFLICT (id) DO UPDATE
		        SET registration_number = EXCLUDED.registration_number,
		            wallet_address      = EXCLUDED.wallet_address,
		            status_id           = EXCLUDED.status_id`, suspendableIssuer)

		published := func(t *testing.T, issuerID int) int {
			t.Helper()
			p := strings.Replace(payload, `"issuer_id": 1`, `"issuer_id": `+itoa(issuerID), 1)
			code, body := do("POST", "/assets/real-estates", mgr, p)
			if code != http.StatusCreated {
				t.Fatalf("create: want 201 got %d: %s", code, body)
			}
			var re map[string]any
			json.Unmarshal([]byte(body), &re)
			id := int(re["id"].(float64))
			if code, body := do("POST", "/assets/real-estates/"+itoa(id)+"/publish", mgr, ""); code != http.StatusOK {
				t.Fatalf("publish: want 200 got %d: %s", code, body)
			}
			return id
		}
		statusOf := func(t *testing.T, id int) int {
			t.Helper()
			var status int
			if err := db.QueryRow(`SELECT status_id FROM ass.real_estate WHERE id = $1`, id).Scan(&status); err != nil {
				t.Fatalf("read status: %v", err)
			}
			return status
		}
		open := func(id int, token string) (int, string) {
			return do("POST", "/assets/real-estates/"+itoa(id)+"/open-fundraising", token, "")
		}

		t.Run("01 anonymous is refused", func(t *testing.T) {
			id := published(t, 1)
			if code, body := open(id, ""); code != http.StatusUnauthorized {
				t.Fatalf("want 401 got %d: %s", code, body)
			}
		})

		t.Run("02 a plain user is refused", func(t *testing.T) {
			id := published(t, 1)
			if code, body := open(id, usr); code != http.StatusForbidden {
				t.Fatalf("want 403 got %d: %s", code, body)
			}
			if got := statusOf(t, id); got != 3 {
				t.Errorf("a refused call moved the asset to status %d", got)
			}
		})

		t.Run("03 an unknown asset is 404", func(t *testing.T) {
			if code, body := open(999999, mgr); code != http.StatusNotFound {
				t.Fatalf("want 404 got %d: %s", code, body)
			}
		})

		t.Run("04 a deleted asset is 404", func(t *testing.T) {
			goneID := mustScanID(t, `
			    INSERT INTO ass.real_estate (title, estate_type, issuer_id, status_id, deleted_at)
			    VALUES ('Gone before it opened', 1, 1, 7, now()) RETURNING id`)
			if code, body := open(goneID, mgr); code != http.StatusNotFound {
				t.Fatalf("want 404 got %d: %s", code, body)
			}
		})

		t.Run("05 a draft is refused and stays a draft", func(t *testing.T) {
			draftID := mustScanID(t, `
			    INSERT INTO ass.real_estate (title, estate_type, issuer_id, status_id)
			    VALUES ('Not announced yet', 1, 1, 1) RETURNING id`)
			code, body := open(draftID, mgr)
			if code != http.StatusConflict {
				t.Fatalf("want 409 got %d: %s", code, body)
			}
			if got := statusOf(t, draftID); got != 1 {
				t.Errorf("draft moved to status %d", got)
			}
		})

		t.Run("06 a published asset opens, stays visible and keeps its token", func(t *testing.T) {
			id := published(t, 1)
			var tokenBefore int
			if err := db.QueryRow(`SELECT token_id FROM ass.real_estate WHERE id = $1`, id).Scan(&tokenBefore); err != nil {
				t.Fatal(err)
			}
			before := deployer.calls

			code, body := open(id, mgr)
			if code != http.StatusOK {
				t.Fatalf("want 200 got %d: %s", code, body)
			}
			var re map[string]any
			json.Unmarshal([]byte(body), &re)
			if re["status"] != "fundraising" || re["active"] != true {
				t.Errorf("want fundraising and active, got %v / %v", re["status"], re["active"])
			}

			var tokenAfter int
			if err := db.QueryRow(`SELECT token_id FROM ass.real_estate WHERE id = $1`, id).Scan(&tokenAfter); err != nil {
				t.Fatal(err)
			}
			if tokenAfter != tokenBefore {
				t.Errorf("the token was repointed: %d then %d", tokenBefore, tokenAfter)
			}
			if got := deployer.calls - before; got != 0 {
				t.Errorf("opening the fundraising deployed %d token(s)", got)
			}
			if code, _ := do("GET", "/assets/real-estates/"+itoa(id), "", ""); code != http.StatusOK {
				t.Errorf("an asset in fundraising is hidden from the public: %d", code)
			}
		})

		t.Run("07 opening twice is not an error", func(t *testing.T) {
			id := published(t, 1)
			if code, body := open(id, mgr); code != http.StatusOK {
				t.Fatalf("first: want 200 got %d: %s", code, body)
			}
			code, body := open(id, mgr)
			if code != http.StatusOK {
				t.Fatalf("second: want 200 got %d: %s", code, body)
			}
			if got := statusOf(t, id); got != 4 {
				t.Errorf("want fundraising (4), got %d", got)
			}
		})

		// The API refuses to suspend an issuer that carries an active asset, so
		// this state is forced in SQL. It is the case the check exists for: a
		// vehicle suspended by hand, or before that guard existed.
		t.Run("08 a suspended issuer cannot open a subscription", func(t *testing.T) {
			id := published(t, suspendableIssuer)
			mustExec(t, `UPDATE ass.issuer SET status_id = 3 WHERE id = $1`, suspendableIssuer)
			t.Cleanup(func() {
				_, _ = db.Exec(`UPDATE ass.issuer SET status_id = 2 WHERE id = $1`, suspendableIssuer)
			})

			code, body := open(id, mgr)
			if code != http.StatusConflict {
				t.Fatalf("want 409 got %d: %s", code, body)
			}
			if got := statusOf(t, id); got != 3 {
				t.Errorf("want published (3), got %d", got)
			}
		})

		for _, c := range []struct {
			name   string
			status int
		}{
			{"09 a funded asset cannot reopen", 5},
			{"09b a closed asset cannot reopen", 6},
		} {
			t.Run(c.name, func(t *testing.T) {
				id := published(t, 1)
				mustExec(t, `UPDATE ass.real_estate SET status_id = $2 WHERE id = $1`, id, c.status)

				code, body := open(id, mgr)
				if code != http.StatusConflict {
					t.Fatalf("want 409 got %d: %s", code, body)
				}
				if got := statusOf(t, id); got != c.status {
					t.Errorf("status moved from %d to %d", c.status, got)
				}
			})
		}

		t.Run("10 an admin may open it too", func(t *testing.T) {
			id := published(t, 1)
			if code, body := open(id, adm); code != http.StatusOK {
				t.Fatalf("want 200 got %d: %s", code, body)
			}
		})

		// publish used to write status 3 whatever the asset held, so a
		// late click on "publish" closed a running subscription without a word.
		// It now refuses to move an asset backwards, and never deploys again.
		for _, c := range []struct {
			name   string
			status int
		}{
			{"11 publish does not close a running fundraising", 4},
			{"12 publish does not reopen a funded asset", 5},
			{"13 publish does not reopen a closed asset", 6},
		} {
			t.Run(c.name, func(t *testing.T) {
				id := published(t, 1)
				mustExec(t, `UPDATE ass.real_estate SET status_id = $2 WHERE id = $1`, id, c.status)
				before := deployer.calls

				code, body := do("POST", "/assets/real-estates/"+itoa(id)+"/publish", mgr, "")
				if code != http.StatusConflict {
					t.Fatalf("want 409 got %d: %s", code, body)
				}
				if got := statusOf(t, id); got != c.status {
					t.Errorf("publish moved the asset from %d to %d", c.status, got)
				}
				if got := deployer.calls - before; got != 0 {
					t.Errorf("publish deployed %d token(s)", got)
				}
			})
		}
	})
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}
