package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	adminsvc "github.com/kyambuthia/sokomoko/internal/service/admin"
	messagingSvc "github.com/kyambuthia/sokomoko/internal/service/messaging"
)

type stubAdminMgmt struct {
	app.AdminService
	categoriesFn func(context.Context) ([]adminsvc.Category, error)
	createCatFn  func(context.Context, *adminsvc.Actor, adminsvc.CategoryInput) error
	partnersFn   func(context.Context) ([]adminsvc.Partner, []adminsvc.PartnerAccount, error)
	reactivateFn func(context.Context, *adminsvc.Actor, string) error
}

func (s *stubAdminMgmt) Categories(ctx context.Context) ([]adminsvc.Category, error) {
	return s.categoriesFn(ctx)
}
func (s *stubAdminMgmt) CreateCategory(ctx context.Context, a *adminsvc.Actor, in adminsvc.CategoryInput) error {
	return s.createCatFn(ctx, a, in)
}
func (s *stubAdminMgmt) Partners(ctx context.Context) ([]adminsvc.Partner, []adminsvc.PartnerAccount, error) {
	return s.partnersFn(ctx)
}
func (s *stubAdminMgmt) ReactivateUser(ctx context.Context, a *adminsvc.Actor, id string) error {
	return s.reactivateFn(ctx, a, id)
}

func TestAdminManagementEndpoints(t *testing.T) {
	adm := &stubAdminMgmt{
		categoriesFn: func(context.Context) ([]adminsvc.Category, error) {
			return []adminsvc.Category{{ID: 1, Name: "Home", Slug: "home"}}, nil
		},
		createCatFn: func(context.Context, *adminsvc.Actor, adminsvc.CategoryInput) error { return nil },
		partnersFn: func(context.Context) ([]adminsvc.Partner, []adminsvc.PartnerAccount, error) {
			return []adminsvc.Partner{{ID: 1, Name: "Urban Goods", Slug: "urban-goods"}}, nil, nil
		},
		reactivateFn: func(context.Context, *adminsvc.Actor, string) error { return nil },
	}
	mux := http.NewServeMux()
	Register(app.New(app.Dependencies{
		Auth:  &stubAuthService{user: &auth.User{ID: 1, Role: domain.RoleAdmin}},
		Admin: adm,
	}), mux)

	catGet := httptest.NewRecorder()
	mux.ServeHTTP(catGet, httptest.NewRequest(http.MethodGet, apiPrefix+"/admin/categories", nil))
	if catGet.Code != http.StatusOK || !strings.Contains(catGet.Body.String(), "home") {
		t.Fatalf("GET categories=%d body=%s", catGet.Code, catGet.Body.String())
	}

	catPost := httptest.NewRecorder()
	catReq := httptest.NewRequest(http.MethodPost, apiPrefix+"/admin/categories", strings.NewReader(`{"name":"Tech","slug":"tech"}`))
	catReq.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(catPost, catReq)
	if catPost.Code != http.StatusCreated {
		t.Fatalf("POST categories=%d body=%s", catPost.Code, catPost.Body.String())
	}

	partGet := httptest.NewRecorder()
	mux.ServeHTTP(partGet, httptest.NewRequest(http.MethodGet, apiPrefix+"/admin/partners", nil))
	if partGet.Code != http.StatusOK || !strings.Contains(partGet.Body.String(), "Urban Goods") {
		t.Fatalf("GET partners=%d body=%s", partGet.Code, partGet.Body.String())
	}

	reactPost := httptest.NewRecorder()
	mux.ServeHTTP(reactPost, httptest.NewRequest(http.MethodPost, apiPrefix+"/admin/team/9/reactivate", nil))
	if reactPost.Code != http.StatusOK {
		t.Fatalf("POST reactivate=%d body=%s", reactPost.Code, reactPost.Body.String())
	}
}

type stubAdminMessaging struct {
	app.MessagingService
	resolveFn func(context.Context, *messagingSvc.Actor, int) error
}

func (s *stubAdminMessaging) ResolveReport(ctx context.Context, actor *messagingSvc.Actor, id int) error {
	return s.resolveFn(ctx, actor, id)
}

func TestAdminMessageReportResolveAcceptsNegativeEncryptedIDs(t *testing.T) {
	var got int
	h := &Handler{app: &app.App{Messaging: &stubAdminMessaging{
		resolveFn: func(_ context.Context, actor *messagingSvc.Actor, id int) error {
			if actor.ID != 1 || actor.Role != domain.RoleAdmin {
				t.Fatalf("actor = %+v", actor)
			}
			got = id
			return nil
		},
	}}}

	for _, raw := range []string{"-1", "7"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/message-reports/"+raw+"/resolve", nil)
		req.SetPathValue("id", raw)
		req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 1, Role: domain.RoleAdmin}))
		h.adminMessageReportResolve(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("id %s: status = %d, want 200 (%s)", raw, rec.Code, rec.Body.String())
		}
		want := 7
		if raw == "-1" {
			want = -1
		}
		if got != want {
			t.Fatalf("id %s: resolve id = %d, want %d", raw, got, want)
		}
	}
}

func TestAdminMessageReportResolveRejectsZeroAndMapsNotFound(t *testing.T) {
	called := false
	h := &Handler{app: &app.App{Messaging: &stubAdminMessaging{
		resolveFn: func(context.Context, *messagingSvc.Actor, int) error {
			called = true
			return messagingSvc.ErrChatNotFound
		},
	}}}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/message-reports/0/resolve", nil)
	req.SetPathValue("id", "0")
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 1, Role: domain.RoleAdmin}))
	h.adminMessageReportResolve(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("zero id status = %d, want 400", rec.Code)
	}
	if body := decodeErrEnvelope(t, rec); body.Code != "invalid_report_id" {
		t.Fatalf("zero id code = %q", body.Code)
	}
	if called {
		t.Fatal("zero id reached the messaging service")
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/message-reports/-3/resolve", nil)
	req.SetPathValue("id", "-3")
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 1, Role: domain.RoleAdmin}))
	h.adminMessageReportResolve(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("not found status = %d, want 404 (%s)", rec.Code, rec.Body.String())
	}
	if body := decodeErrEnvelope(t, rec); body.Code != "report_not_found" {
		t.Fatalf("not found code = %q", body.Code)
	}
}
