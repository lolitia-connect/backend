package stripe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stripe/stripe-go/v81"
	"github.com/stripe/stripe-go/v81/webhook"
)

func TestStripeAlipay(t *testing.T) {
	t.Skipf("Skip TestStripeAlipay test")
	client := NewClient(Config{
		WebhookSecret: "",
	})
	order := Order{
		OrderNo:   "JS20210719123456789",
		Subscribe: "测试",
		Amount:    100,
		Currency:  string(stripe.CurrencyGBP),
		Payment:   "alipay",
	}
	user := User{
		UserId: 1,
		Email:  "tension@ppanel.dev",
	}
	result, err := client.CreateCheckoutSession(&order, &user, "https://example.com/success", "https://example.com/cancel")
	if err != nil {
		t.Error(err.Error())
	}
	t.Logf("CheckoutURL: %s\n", result.CheckoutURL)
}

func TestStripeWechat(t *testing.T) {
	t.Skipf("Skip TestStripeWechat test")
	client := NewClient(Config{
		SecretKey:     "SecretKey",
		PublicKey:     "PublicKey",
		WebhookSecret: "",
	})
	order := Order{
		OrderNo:   "JS20210719123456789",
		Subscribe: "测试",
		Amount:    100,
		Currency:  string(stripe.CurrencyGBP),
		Payment:   "wechat_pay",
	}
	user := User{
		UserId: 1,
		Email:  "tension@ppanel.dev",
	}
	result, err := client.CreateCheckoutSession(&order, &user, "https://example.com/success", "https://example.com/cancel")
	if err != nil {
		t.Error(err.Error())
	}
	t.Logf("CheckoutURL: %s\n", result.CheckoutURL)
}

func TestCurrencyAmountRoundTrip(t *testing.T) {
	for _, test := range []struct {
		currency               string
		amount, rounded, units int64
	}{
		{"USD", 1029, 1029, 1029}, {"JPY", 1050, 1100, 11}, {"JPY", 1049, 1000, 10},
		{"KWD", 1029, 1029, 10290}, {"BHD", 1, 1, 10},
	} {
		amount := RoundHundredths(test.amount, test.currency)
		units := ToStripeAmount(amount, test.currency)
		if amount != test.rounded || units != test.units || FromStripeAmount(units, test.currency) != amount {
			t.Fatalf("currency %s: rounded %d, units %d", test.currency, amount, units)
		}
	}
}

func TestSearchStripeCustomerByEmailOrUserID(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		queries = append(queries, request.URL.Query().Get("query"))
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Query().Get("query") == "email:'missing@example.com'" {
			_, _ = writer.Write([]byte(`{"object":"search_result","data":[],"has_more":false}`))
			return
		}
		_, _ = writer.Write([]byte(`{"object":"search_result","data":[{"id":"cus_fixture","email":"customer@example.com"}],"has_more":false}`))
	}))
	defer server.Close()

	client := NewClient(Config{SecretKey: "fixture-key"})
	client.backend = stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{
		URL:               stripe.String(server.URL),
		HTTPClient:        server.Client(),
		MaxNetworkRetries: stripe.Int64(0),
	})
	byEmail, err := client.SearchStripeCustomer(&User{UserId: 7, Email: "customer@example.com"})
	if err != nil || byEmail == nil || byEmail.ID != "cus_fixture" {
		t.Fatalf("customer by email = %#v, %v", byEmail, err)
	}
	byUserID, err := client.SearchStripeCustomer(&User{UserId: 7})
	if err != nil || byUserID == nil || byUserID.ID != "cus_fixture" {
		t.Fatalf("customer by user id = %#v, %v", byUserID, err)
	}
	missing, err := client.SearchStripeCustomer(&User{Email: "missing@example.com"})
	if err != nil || missing != nil {
		t.Fatalf("missing customer = %#v, %v", missing, err)
	}
	if len(queries) != 3 || queries[0] != "email:'customer@example.com'" || queries[1] != "metadata['user_id']:'7'" {
		t.Fatalf("customer search queries = %#v", queries)
	}
}

func TestSearchStripeCustomerReturnsProviderError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusBadRequest)
		_, _ = writer.Write([]byte(`{"error":{"message":"invalid query"}}`))
	}))
	defer server.Close()
	client := NewClient(Config{SecretKey: "fixture-key"})
	client.backend = stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{
		URL:               stripe.String(server.URL),
		HTTPClient:        server.Client(),
		MaxNetworkRetries: stripe.Int64(0),
	})
	if _, err := client.SearchStripeCustomer(&User{Email: "broken@example.com"}); err == nil {
		t.Fatal("provider error was ignored")
	}
}

func TestCheckoutClientUsesInstanceKeyAndIdempotency(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer account-key" {
			t.Error("checkout did not use the instance key")
		}
		if request.Header.Get("Idempotency-Key") != "checkout:order-1" {
			t.Error("checkout has no stable idempotency key")
		}
		if err := request.ParseForm(); err != nil {
			t.Error(err)
		}
		if request.Form.Get("line_items[0][price_data][unit_amount]") != "11" {
			t.Error("incorrect zero-decimal amount")
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"id":"cs_test","url":"https://checkout.example/session"}`))
	}))
	defer server.Close()
	client := NewClient(Config{SecretKey: "account-key"})
	client.backend = stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{URL: stripe.String(server.URL), HTTPClient: server.Client(), MaxNetworkRetries: stripe.Int64(0)})
	globalKey := stripe.Key
	result, err := client.CreateCheckoutSessionContext(context.Background(), &Order{OrderNo: "order-1", Amount: 1050, Currency: "JPY", Payment: "card"}, &User{}, "https://site.example/paid", "https://site.example/canceled")
	if err != nil || result.TradeNo != "cs_test" {
		t.Fatalf("checkout failed: %v", err)
	}
	if stripe.Key != globalKey {
		t.Fatal("Stripe client changed the global account key")
	}
}

func TestFindCheckoutSessionByOrderReference(t *testing.T) {
	createdAfter := time.Unix(1700000000, 0)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/checkout/sessions" {
			t.Errorf("unexpected path %s", request.URL.Path)
		}
		if got := request.URL.Query().Get("created[gte]"); got != "1700000000" {
			t.Errorf("created lower bound = %q, want %q", got, "1700000000")
		}
		// An upper bound could hide the Session that is still payable, so the
		// lookup must cover everything created since the order.
		if got := request.URL.Query().Get("created[lte]"); got != "" {
			t.Errorf("created upper bound = %q, want none", got)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"object":"list","data":[
			{"id":"cs_other","client_reference_id":"other","metadata":{"order_no":"order-1"},"amount_total":1050,"currency":"jpy"},
			{"id":"cs_order","metadata":{"order_no":"order-1"},"amount_total":1050,"currency":"jpy"}
		],"has_more":false}`))
	}))
	defer server.Close()

	client := NewClient(Config{SecretKey: "account-key"})
	client.backend = stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{
		URL:               stripe.String(server.URL),
		HTTPClient:        server.Client(),
		MaxNetworkRetries: stripe.Int64(0),
	})
	result, err := client.FindCheckoutSession(context.Background(), "order-1", createdAfter)
	if err != nil {
		t.Fatalf("find checkout session: %v", err)
	}
	if result == nil || result.ID != "cs_order" {
		t.Fatalf("checkout session = %#v, want cs_order", result)
	}
}

type stripeTestTransport func(*http.Request) (*http.Response, error)

func (f stripeTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestCancelCheckoutRespectsProviderPaymentState(t *testing.T) {
	for _, test := range []struct {
		name, reference, fetchPath, state, mutation string
		processing, settled                         bool
	}{
		{"open checkout expires", "cs_open", "/v1/checkout/sessions/cs_open", `{"status":"open","payment_status":"unpaid"}`, "/expire", false, false},
		{"paid checkout is preserved", "cs_paid", "/v1/checkout/sessions/cs_paid", `{"status":"complete","payment_status":"paid"}`, "", false, true},
		{"async checkout stays reserved", "cs_pending", "/v1/checkout/sessions/cs_pending", `{"status":"complete","payment_status":"unpaid","payment_intent":{"status":"processing"}}`, "", true, false},
		{"definitively failed checkout releases", "cs_failed", "/v1/checkout/sessions/cs_failed", `{"status":"complete","payment_status":"unpaid","payment_intent":{"status":"requires_payment_method"}}`, "", false, false},
		{"expired checkout needs no mutation", "cs_expired", "/v1/checkout/sessions/cs_expired", `{"status":"expired","payment_status":"unpaid"}`, "", false, false},
		{"unconfirmed intent cancels", "pi_new", "/v1/payment_intents/pi_new", `{"status":"requires_confirmation"}`, "/cancel", false, false},
		{"processing intent stays reserved", "pi_pending", "/v1/payment_intents/pi_pending", `{"status":"processing"}`, "", true, false},
		{"settled intent is preserved", "pi_paid", "/v1/payment_intents/pi_paid", `{"status":"succeeded"}`, "", false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls []string
			transport := stripeTestTransport(func(req *http.Request) (*http.Response, error) {
				calls = append(calls, req.Method+" "+req.URL.Path)
				if req.Method == http.MethodGet && strings.HasPrefix(test.reference, "cs_") && req.URL.Query().Get("expand[0]") != "payment_intent" {
					t.Error("checkout did not request the payment intent status")
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(test.state))}, nil
			})
			client := NewClient(Config{SecretKey: "fixture-key"})
			client.backend = stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{HTTPClient: &http.Client{Transport: transport}, MaxNetworkRetries: stripe.Int64(0)})
			err := client.CancelCheckout(t.Context(), test.reference)
			switch {
			case test.processing:
				if !errors.Is(err, ErrPaymentProcessing) {
					t.Fatalf("processing payment returned %v", err)
				}
			case test.settled:
				if err == nil || !strings.Contains(err.Error(), "settled") {
					t.Fatalf("settled payment returned %v", err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
			}
			want := "GET " + test.fetchPath
			if test.mutation != "" {
				want += ",POST " + test.fetchPath + test.mutation
			}
			if got := strings.Join(calls, ","); got != want {
				t.Fatalf("provider requests = %s, want %s", got, want)
			}
		})
	}
}

func TestCheckoutNotificationRequiresPaymentStatus(t *testing.T) {
	for _, eventType := range []string{"checkout.session.completed", "checkout.session.async_payment_succeeded"} {
		for _, paid := range []bool{false, true} {
			status := "unpaid"
			if paid {
				status = "paid"
			}
			payload, err := json.Marshal(map[string]any{
				"id": "evt_test", "object": "event", "type": eventType, "api_version": stripe.APIVersion,
				"data": map[string]any{"object": map[string]any{"id": "cs_test", "client_reference_id": "order", "payment_status": status, "amount_total": 11, "currency": "jpy"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			signature := fmt.Sprintf("t=%d,v1=%x", now.Unix(), webhook.ComputeSignature(now, payload, "signing-secret"))
			result, err := NewClient(Config{WebhookSecret: "signing-secret"}).ParseNotify(payload, signature)
			if err != nil || result.Paid != paid || result.Amount != 1100 || !strings.EqualFold(result.Currency, "JPY") {
				t.Fatalf("paid %t: notification %+v, %v", paid, result, err)
			}
		}
	}
}
