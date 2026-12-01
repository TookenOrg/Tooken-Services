package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/TookenOrg/tooken-services/internal/api/router"
	"github.com/TookenOrg/tooken-services/internal/api/server"
	authUtils "github.com/TookenOrg/tooken-services/internal/auth/utils"
	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/gin-gonic/gin"
)

type trexInitSpy struct {
	mu      sync.Mutex
	calls   []string
	dvpReqs []server.DeployDvPEscrowRequest
}

func (s *trexInitSpy) record(call string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, call)
}

func (s *trexInitSpy) recorded() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

func (s *trexInitSpy) DeployAllImplementations(context.Context) ([]server.ContractDetails, error) {
	s.record("implementations")
	return nil, nil
}

func (s *trexInitSpy) DeployIdentityFactory(context.Context) (server.ContractDetails, error) {
	s.record("identity factory")
	return server.ContractDetails{}, nil
}

func (s *trexInitSpy) ConfigureAuthority(context.Context) (server.TxHashName, error) {
	s.record("authority")
	return server.TxHashName{}, nil
}

func (s *trexInitSpy) DeployAndInitTrexFactory(context.Context) error {
	s.record("TREX factory")
	return nil
}

func (s *trexInitSpy) DeployTrexSuite(context.Context) ([]server.ContractDetails, error) {
	s.record("suite")
	return nil, nil
}

func (s *trexInitSpy) DeployDvPEscrow(_ context.Context, req server.DeployDvPEscrowRequest) (server.ContractDetails, error) {
	s.mu.Lock()
	s.calls = append(s.calls, "dvp escrow")
	s.dvpReqs = append(s.dvpReqs, req)
	s.mu.Unlock()
	return server.ContractDetails{
		Name:    "DVP_ESCROW",
		Address: "0x000000000000000000000000000000000000dEaD",
	}, nil
}

func (s *trexInitSpy) recordedDvPRequests() []server.DeployDvPEscrowRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]server.DeployDvPEscrowRequest(nil), s.dvpReqs...)
}

func newTrexInitTestEngine(t *testing.T) (*gin.Engine, *Handler, *trexInitSpy) {
	t.Helper()

	spy := &trexInitSpy{}
	h := NewHandler()
	h.trexInitSvc = spy
	t.Cleanup(h.WaitBackground)

	engine, err := router.New(h, "../../../api/openapi.yaml", []string{"http://localhost:3000"})
	if err != nil {
		t.Fatalf("router.New: %v", err)
	}
	return engine, h, spy
}

func trexInitToken(t *testing.T, role string) string {
	t.Helper()
	token, err := authUtils.GenerateJWT(42, "staff@tooken.test", role)
	if err != nil {
		t.Fatalf("GenerateJWT: %v", err)
	}
	return token
}

func callTrexInit(engine *gin.Engine, h *Handler, path, token string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, globals.BaseURL+path, bytes.NewReader(body))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, req)
	h.WaitBackground()
	return response
}

func TestTrexInitializationRequiresExplicitEnablement(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dvpBody, err := json.Marshal(server.DeployDvPEscrowRequest{
		EurcAddress:        "0x808456652fdb597867f38412077A9182bf77359F",
		UsdcAddress:        "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
		FeeTreasuryAddress: "0x70997970C51812dc3A010C7d01b50e0d17dc79C8",
	})
	if err != nil {
		t.Fatal(err)
	}
	roles := []struct {
		name  string
		token string
		staff bool
	}{
		{name: "anonymous"},
		{name: "USER", token: trexInitToken(t, authUtils.RoleUser)},
		{name: "MANAGER", token: trexInitToken(t, authUtils.RoleManager), staff: true},
		{name: "ADMIN", token: trexInitToken(t, authUtils.RoleAdmin), staff: true},
	}
	routes := []struct {
		path       string
		operation  string
		wantStatus int
		body       []byte
	}{
		{"/trex/init/implementations", "implementations", http.StatusAccepted, nil},
		{"/trex/init/contract/factory/identity", "identity factory", http.StatusOK, nil},
		{"/trex/init/authority/configure", "authority", http.StatusOK, nil},
		{"/trex/init/contract/factory/trexFactory", "TREX factory", http.StatusAccepted, nil},
		{"/trex/init/suite/deploy", "suite", http.StatusAccepted, nil},
		{"/trex/init/dvp-escrow", "dvp escrow", http.StatusAccepted, dvpBody},
	}
	configurations := []struct {
		name    string
		value   string
		unset   bool
		enabled bool
	}{
		{name: "absent", unset: true},
		{name: "empty"},
		{name: "false", value: "false"},
		{name: "invalid", value: "ture"},
		{name: "uppercase", value: "TRUE"},
		{name: "mixed case", value: "True"},
		{name: "leading space", value: " true"},
		{name: "trailing space", value: "true "},
		{name: "trailing newline", value: "true\n"},
		{name: "numeric", value: "1"},
		{name: "yes", value: "yes"},
		{name: "enabled", value: "true", enabled: true},
	}

	for _, cfg := range configurations {
		t.Run(cfg.name, func(t *testing.T) {
			t.Setenv("TREX_INIT_ENABLED", cfg.value)
			if cfg.unset {
				if err := os.Unsetenv("TREX_INIT_ENABLED"); err != nil {
					t.Fatal(err)
				}
			}
			engine, h, spy := newTrexInitTestEngine(t)

			for _, route := range routes {
				for _, role := range roles {
					before := len(spy.recorded())
					response := callTrexInit(engine, h, route.path, role.token, route.body)

					wantStatus := http.StatusForbidden
					if role.name == "anonymous" {
						wantStatus = http.StatusUnauthorized
					} else if cfg.enabled && role.staff {
						wantStatus = route.wantStatus
					}
					if response.Code != wantStatus {
						t.Errorf("%s as %s: status = %d, want %d; body = %s",
							route.path, role.name, response.Code, wantStatus, response.Body.String())
					}

					calls := spy.recorded()
					if cfg.enabled && role.staff {
						if len(calls) != before+1 || calls[len(calls)-1] != route.operation {
							t.Errorf("%s as %s: calls = %v, want one %q call",
								route.path, role.name, calls[before:], route.operation)
						}
					} else if len(calls) != before {
						t.Errorf("%s as %s unexpectedly started %v", route.path, role.name, calls[before:])
					}

					if role.name == "anonymous" || role.name == "USER" || (role.staff && !cfg.enabled) {
						var body server.APIResponse
						if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
							t.Fatalf("%s: invalid JSON: %v", route.path, err)
						}
						wantMessage := "TREX initialization is disabled."
						switch role.name {
						case "anonymous":
							wantMessage = "Authorization header required"
						case "USER":
							wantMessage = "Your account is not allowed to perform this operation."
						}
						if body.Message != wantMessage {
							t.Errorf("%s as %s: message = %q, want %q", route.path, role.name, body.Message, wantMessage)
						}
					}
				}
			}

			if !cfg.enabled {
				for _, path := range []string{"/health", "/trex/suite"} {
					req := httptest.NewRequest(http.MethodGet, globals.BaseURL+path, nil)
					response := httptest.NewRecorder()
					engine.ServeHTTP(response, req)
					if response.Code != http.StatusOK {
						t.Errorf("GET %s with initialization disabled = %d, want 200", path, response.Code)
					}
				}
			}
		})
	}
}

func TestTrexInitializationSettingIsCapturedAtStartup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	token := trexInitToken(t, authUtils.RoleManager)
	for _, tc := range []struct {
		name       string
		initial    string
		later      string
		unset      bool
		wantStatus int
		wantCalls  int
	}{
		{"closed stays closed", "false", "true", false, http.StatusForbidden, 0},
		{"open stays open", "true", "false", false, http.StatusAccepted, 1},
		{"open stays open after removal", "true", "", true, http.StatusAccepted, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TREX_INIT_ENABLED", tc.initial)
			engine, h, spy := newTrexInitTestEngine(t)
			t.Setenv("TREX_INIT_ENABLED", tc.later)
			if tc.unset {
				if err := os.Unsetenv("TREX_INIT_ENABLED"); err != nil {
					t.Fatal(err)
				}
			}

			response := callTrexInit(engine, h, "/trex/init/implementations", token, nil)
			if response.Code != tc.wantStatus {
				t.Errorf("status after environment change = %d, want %d", response.Code, tc.wantStatus)
			}
			if calls := spy.recorded(); len(calls) != tc.wantCalls {
				t.Errorf("calls after environment change = %v, want %d", calls, tc.wantCalls)
			}
		})
	}
}

func TestNewHandlerSharesBlockchainServiceForTrexInitialization(t *testing.T) {
	t.Setenv("TREX_INIT_ENABLED", "true")
	h := NewHandler()
	if h.blockchainSvc == nil || h.trexInitSvc != h.blockchainSvc {
		t.Fatal("TREX initialization must use the shared blockchain service")
	}
}

func TestDvPEscrowInitRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const (
		validEURC     = "0x808456652fdb597867f38412077A9182bf77359F"
		validUSDC     = "0x036CbD53842c5426634e7929541eC2318f3dCF7e"
		validTreasury = "0x70997970C51812dc3A010C7d01b50e0d17dc79C8"
		validOwner    = "0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC"
		zeroAddr      = "0x0000000000000000000000000000000000000000"
	)

	validPayload, err := json.Marshal(server.DeployDvPEscrowRequest{
		EurcAddress:        validEURC,
		UsdcAddress:        validUSDC,
		FeeTreasuryAddress: validTreasury,
	})
	if err != nil {
		t.Fatal(err)
	}

	userToken := trexInitToken(t, authUtils.RoleUser)
	managerToken := trexInitToken(t, authUtils.RoleManager)
	adminToken := trexInitToken(t, authUtils.RoleAdmin)

	t.Run("rejects unauthenticated caller with 401", func(t *testing.T) {
		t.Setenv("TREX_INIT_ENABLED", "true")
		engine, h, spy := newTrexInitTestEngine(t)

		res := callTrexInit(engine, h, "/trex/init/dvp-escrow", "", validPayload)
		if res.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401; body = %s", res.Code, res.Body.String())
		}
		if len(spy.recorded()) != 0 {
			t.Fatalf("unexpected spy calls: %v", spy.recorded())
		}
	})

	t.Run("rejects USER role with 403 even with invalid body", func(t *testing.T) {
		t.Setenv("TREX_INIT_ENABLED", "true")
		engine, h, spy := newTrexInitTestEngine(t)

		res := callTrexInit(engine, h, "/trex/init/dvp-escrow", userToken, []byte(`{not-json`))
		if res.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403; body = %s", res.Code, res.Body.String())
		}
		if len(spy.recorded()) != 0 {
			t.Fatalf("unexpected spy calls: %v", spy.recorded())
		}
	})

	t.Run("rejects staff caller with 403 before body validation when initialization is disabled", func(t *testing.T) {
		if err := os.Unsetenv("TREX_INIT_ENABLED"); err != nil {
			t.Fatal(err)
		}
		engine, h, spy := newTrexInitTestEngine(t)

		res := callTrexInit(engine, h, "/trex/init/dvp-escrow", managerToken, []byte(`{not-json`))
		if res.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403; body = %s", res.Code, res.Body.String())
		}
		if len(spy.recorded()) != 0 {
			t.Fatalf("unexpected spy calls: %v", spy.recorded())
		}
	})

	t.Run("rejects empty or malformed JSON with 400", func(t *testing.T) {
		t.Setenv("TREX_INIT_ENABLED", "true")
		engine, h, spy := newTrexInitTestEngine(t)

		for _, payload := range [][]byte{nil, {}, []byte(`{malformed`)} {
			res := callTrexInit(engine, h, "/trex/init/dvp-escrow", managerToken, payload)
			if res.Code != http.StatusBadRequest {
				t.Fatalf("payload %q: status = %d, want 400; body = %s", string(payload), res.Code, res.Body.String())
			}
		}
		if len(spy.recorded()) != 0 {
			t.Fatalf("unexpected spy calls: %v", spy.recorded())
		}
	})

	t.Run("rejects missing, short, zero, duplicate, or invalid owner addresses synchronously with 400", func(t *testing.T) {
		t.Setenv("TREX_INIT_ENABLED", "true")
		engine, h, spy := newTrexInitTestEngine(t)

		invalidOwner := "abc"
		zeroOwner := zeroAddr

		badRequests := []struct {
			name string
			req  server.DeployDvPEscrowRequest
		}{
			{
				name: "empty usdcAddress",
				req: server.DeployDvPEscrowRequest{
					EurcAddress:        validEURC,
					UsdcAddress:        "",
					FeeTreasuryAddress: validTreasury,
				},
			},
			{
				name: "short usdcAddress",
				req: server.DeployDvPEscrowRequest{
					EurcAddress:        validEURC,
					UsdcAddress:        "0x123",
					FeeTreasuryAddress: validTreasury,
				},
			},
			{
				name: "zero usdcAddress",
				req: server.DeployDvPEscrowRequest{
					EurcAddress:        validEURC,
					UsdcAddress:        zeroAddr,
					FeeTreasuryAddress: validTreasury,
				},
			},
			{
				name: "missing eurcAddress",
				req: server.DeployDvPEscrowRequest{
					UsdcAddress:        validUSDC,
					FeeTreasuryAddress: validTreasury,
				},
			},
			{
				name: "zero feeTreasuryAddress",
				req: server.DeployDvPEscrowRequest{
					EurcAddress:        validEURC,
					UsdcAddress:        validUSDC,
					FeeTreasuryAddress: zeroAddr,
				},
			},
			{
				name: "identical eurcAddress and usdcAddress with different casing",
				req: server.DeployDvPEscrowRequest{
					EurcAddress:        strings.ToLower(validEURC),
					UsdcAddress:        validEURC,
					FeeTreasuryAddress: validTreasury,
				},
			},
			{
				name: "invalid ownerAddress",
				req: server.DeployDvPEscrowRequest{
					EurcAddress:        validEURC,
					UsdcAddress:        validUSDC,
					FeeTreasuryAddress: validTreasury,
					OwnerAddress:       &invalidOwner,
				},
			},
			{
				name: "zero ownerAddress",
				req: server.DeployDvPEscrowRequest{
					EurcAddress:        validEURC,
					UsdcAddress:        validUSDC,
					FeeTreasuryAddress: validTreasury,
					OwnerAddress:       &zeroOwner,
				},
			},
		}

		for _, tc := range badRequests {
			raw, err := json.Marshal(tc.req)
			if err != nil {
				t.Fatal(err)
			}
			res := callTrexInit(engine, h, "/trex/init/dvp-escrow", managerToken, raw)
			if res.Code != http.StatusBadRequest {
				t.Fatalf("%s: status = %d, want 400; body = %s", tc.name, res.Code, res.Body.String())
			}
		}

		if len(spy.recorded()) != 0 {
			t.Fatalf("invalid requests must not launch background work, got %v", spy.recorded())
		}
	})

	t.Run("accepts valid MANAGER and ADMIN payloads with 202 and forwards request to background service", func(t *testing.T) {
		t.Setenv("TREX_INIT_ENABLED", "true")
		engine, h, spy := newTrexInitTestEngine(t)

		res := callTrexInit(engine, h, "/trex/init/dvp-escrow", managerToken, validPayload)
		if res.Code != http.StatusAccepted {
			t.Fatalf("MANAGER status = %d, want 202; body = %s", res.Code, res.Body.String())
		}

		owner := validOwner
		withOwnerPayload, err := json.Marshal(server.DeployDvPEscrowRequest{
			EurcAddress:        validEURC,
			UsdcAddress:        validUSDC,
			FeeTreasuryAddress: validTreasury,
			OwnerAddress:       &owner,
		})
		if err != nil {
			t.Fatal(err)
		}

		resAdmin := callTrexInit(engine, h, "/trex/init/dvp-escrow", adminToken, withOwnerPayload)
		if resAdmin.Code != http.StatusAccepted {
			t.Fatalf("ADMIN status = %d, want 202; body = %s", resAdmin.Code, resAdmin.Body.String())
		}

		gotReqs := spy.recordedDvPRequests()
		if len(gotReqs) != 2 {
			t.Fatalf("expected 2 background DeployDvPEscrow calls, got %d", len(gotReqs))
		}
		if gotReqs[0].EurcAddress != validEURC || gotReqs[0].UsdcAddress != validUSDC || gotReqs[0].FeeTreasuryAddress != validTreasury || gotReqs[0].OwnerAddress != nil {
			t.Fatalf("unexpected first background request: %+v", gotReqs[0])
		}
		if gotReqs[1].OwnerAddress == nil || *gotReqs[1].OwnerAddress != validOwner {
			t.Fatalf("unexpected second background request ownerAddress: %+v", gotReqs[1])
		}
	})
}
