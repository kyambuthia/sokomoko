package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kyambuthia/sokomoko/internal/app"
	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/domain"
	messagingSvc "github.com/kyambuthia/sokomoko/internal/service/messaging"
)

type bookingMessagesStub struct {
	app.MessagingService
	contactsFn  func(context.Context, *messagingSvc.Actor, messagingSvc.ChatTarget) ([]messagingSvc.ChatContact, error)
	inboxFn     func(context.Context, *messagingSvc.Actor, int) (messagingSvc.ChatInbox, error)
	startFn     func(context.Context, *messagingSvc.Actor, messagingSvc.ChatTarget, string, string) (int, error)
	encryptedFn func(context.Context, *messagingSvc.Actor, messagingSvc.EncryptedRequest) (messagingSvc.EncryptedResponse, error)
}

func (s *bookingMessagesStub) Contacts(ctx context.Context, actor *messagingSvc.Actor, target messagingSvc.ChatTarget) ([]messagingSvc.ChatContact, error) {
	return s.contactsFn(ctx, actor, target)
}

func (s *bookingMessagesStub) Inbox(ctx context.Context, actor *messagingSvc.Actor, before int) (messagingSvc.ChatInbox, error) {
	return s.inboxFn(ctx, actor, before)
}

func (s *bookingMessagesStub) Start(ctx context.Context, actor *messagingSvc.Actor, target messagingSvc.ChatTarget, body, nonce string) (int, error) {
	return s.startFn(ctx, actor, target, body, nonce)
}

func (s *bookingMessagesStub) Encrypted(ctx context.Context, actor *messagingSvc.Actor, input messagingSvc.EncryptedRequest) (messagingSvc.EncryptedResponse, error) {
	return s.encryptedFn(ctx, actor, input)
}

func bookingMessagesRequest(method, target, body string) *http.Request {
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, reader)
	return req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: 8, Role: domain.RoleUser}))
}

func TestBookingMessageContactsGET(t *testing.T) {
	var gotTarget messagingSvc.ChatTarget
	var gotActor *messagingSvc.Actor
	h := &Handler{app: app.New(app.Dependencies{
		Messaging: &bookingMessagesStub{
			contactsFn: func(_ context.Context, actor *messagingSvc.Actor, target messagingSvc.ChatTarget) ([]messagingSvc.ChatContact, error) {
				gotActor, gotTarget = actor, target
				return []messagingSvc.ChatContact{{
					ConversationID: 17,
					Target:         target,
					Name:           "Cut & Co",
					Context:        "Appointment #42 · Haircut",
					Shared:         true,
				}}, nil
			},
		},
	})}

	rec := httptest.NewRecorder()
	h.messageContacts(rec, bookingMessagesRequest(http.MethodGet, apiPrefix+"/messages/contacts?service_booking_id=42", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
	}
	if gotActor == nil || gotActor.ID != 8 {
		t.Fatalf("actor = %+v; want user 8", gotActor)
	}
	if gotTarget.ServiceBookingID != 42 {
		t.Fatalf("target = %+v; want service_booking_id 42", gotTarget)
	}

	contacts := decodeEnvelope[[]messagingSvc.ChatContact](t, rec)
	if len(contacts) != 1 || contacts[0].ConversationID != 17 || contacts[0].Target.ServiceBookingID != 42 {
		t.Fatalf("contacts = %+v; want the appointment conversation", contacts)
	}
}

func TestBookingMessageContactsRejectsInvalidServiceBookingID(t *testing.T) {
	for _, raw := range []string{"abc", "-1", "0"} {
		t.Run(raw, func(t *testing.T) {
			called := false
			h := &Handler{app: app.New(app.Dependencies{
				Messaging: &bookingMessagesStub{
					contactsFn: func(context.Context, *messagingSvc.Actor, messagingSvc.ChatTarget) ([]messagingSvc.ChatContact, error) {
						called = true
						return nil, nil
					},
				},
			})}

			rec := httptest.NewRecorder()
			h.messageContacts(rec, bookingMessagesRequest(http.MethodGet, apiPrefix+"/messages/contacts?service_booking_id="+raw, ""))
			if called {
				t.Fatal("contacts service was called for an invalid service_booking_id")
			}
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d; want 400: %s", rec.Code, rec.Body.String())
			}
			if errBody := decodeErrEnvelope(t, rec); errBody.Code != "invalid_message" {
				t.Fatalf("error code = %q; want invalid_message", errBody.Code)
			}
		})
	}

	t.Run("negative JSON target", func(t *testing.T) {
		called := false
		h := &Handler{app: app.New(app.Dependencies{
			Messaging: &bookingMessagesStub{
				contactsFn: func(context.Context, *messagingSvc.Actor, messagingSvc.ChatTarget) ([]messagingSvc.ChatContact, error) {
					called = true
					return nil, nil
				},
			},
		})}

		rec := httptest.NewRecorder()
		h.messageContacts(rec, bookingMessagesRequest(http.MethodPost, apiPrefix+"/messages/contacts", `{"service_booking_id":-1}`))
		if called {
			t.Fatal("contacts service was called for a negative JSON service_booking_id")
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d; want 400: %s", rec.Code, rec.Body.String())
		}
	})
}

func TestBookingMessageTargetForwarding(t *testing.T) {
	t.Run("conversation start forwards the appointment target", func(t *testing.T) {
		var gotTarget messagingSvc.ChatTarget
		var gotBody, gotNonce string
		h := &Handler{app: app.New(app.Dependencies{
			Messaging: &bookingMessagesStub{
				startFn: func(_ context.Context, _ *messagingSvc.Actor, target messagingSvc.ChatTarget, body, nonce string) (int, error) {
					gotTarget, gotBody, gotNonce = target, body, nonce
					return 99, nil
				},
			},
		})}

		rec := httptest.NewRecorder()
		h.messages(rec, bookingMessagesRequest(http.MethodPost, apiPrefix+"/messages",
			`{"target":{"service_booking_id":42},"body":"See you soon","nonce":"0123456789abcdef0123456789abcdef"}`))
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d; want 201: %s", rec.Code, rec.Body.String())
		}
		if gotTarget.ServiceBookingID != 42 || gotBody != "See you soon" || gotNonce != "0123456789abcdef0123456789abcdef" {
			t.Fatalf("start args = target %+v body %q nonce %q", gotTarget, gotBody, gotNonce)
		}
		if result := decodeEnvelope[struct {
			ID int `json:"id"`
		}](t, rec); result.ID != 99 {
			t.Fatalf("conversation id = %d; want 99", result.ID)
		}
	})

	t.Run("encrypted start forwards the signed payload and response context", func(t *testing.T) {
		payload := `{"target":{"service_booking_id":42}}`
		body, err := json.Marshal(map[string]string{
			"op":        "start",
			"device_id": "device-1",
			"nonce":     "nonce-1",
			"payload":   payload,
			"signature": "signature-1",
		})
		if err != nil {
			t.Fatal(err)
		}
		var got messagingSvc.EncryptedRequest
		h := &Handler{app: app.New(app.Dependencies{
			Messaging: &bookingMessagesStub{
				encryptedFn: func(_ context.Context, _ *messagingSvc.Actor, input messagingSvc.EncryptedRequest) (messagingSvc.EncryptedResponse, error) {
					got = input
					return messagingSvc.EncryptedResponse{
						ConversationID: 99,
						Conversation: &domain.ChatConversation{
							ID:               99,
							ServiceBookingID: 42,
							Context:          "Appointment #42 · Haircut",
							Shared:           true,
						},
					}, nil
				},
			},
		})}

		rec := httptest.NewRecorder()
		h.encryptedChat(rec, bookingMessagesRequest(http.MethodPost, apiPrefix+"/encrypted-chat", string(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
		}
		if got.Op != "start" || got.Payload != payload || got.DeviceID != "device-1" {
			t.Fatalf("encrypted request = %+v; want the original signed start payload", got)
		}
		result := decodeEnvelope[struct {
			ConversationID int `json:"conversation_id"`
			Conversation   struct {
				ServiceBookingID int64  `json:"service_booking_id"`
				Context          string `json:"context"`
			} `json:"conversation"`
		}](t, rec)
		if result.ConversationID != 99 || result.Conversation.ServiceBookingID != 42 {
			t.Fatalf("encrypted response = %+v; want appointment conversation 99", result)
		}
	})

	t.Run("inbox conversation responses carry service_booking_id", func(t *testing.T) {
		h := &Handler{app: app.New(app.Dependencies{
			Messaging: &bookingMessagesStub{
				inboxFn: func(context.Context, *messagingSvc.Actor, int) (messagingSvc.ChatInbox, error) {
					return messagingSvc.ChatInbox{Conversations: []domain.ChatConversation{{
						ID:               99,
						ServiceBookingID: 42,
						Context:          "Appointment #42 · Haircut",
					}}}, nil
				},
			},
		})}

		rec := httptest.NewRecorder()
		h.messages(rec, bookingMessagesRequest(http.MethodGet, apiPrefix+"/messages", ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; want 200: %s", rec.Code, rec.Body.String())
		}
		inbox := decodeEnvelope[messagingSvc.ChatInbox](t, rec)
		if len(inbox.Conversations) != 1 || inbox.Conversations[0].ServiceBookingID != 42 {
			t.Fatalf("inbox = %+v; want appointment conversation 42", inbox)
		}
	})
}
