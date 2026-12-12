package order

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/perfect-panel/server/internal/logic/public/portal"
	"github.com/perfect-panel/server/internal/model/coupon"
	"github.com/perfect-panel/server/internal/model/log"
	"github.com/perfect-panel/server/internal/model/order"
	"github.com/perfect-panel/server/internal/model/payment"
	"github.com/perfect-panel/server/internal/model/subscribe"
	"github.com/perfect-panel/server/internal/model/wallet"
	"github.com/perfect-panel/server/internal/repository"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/internal/types"
	"github.com/perfect-panel/server/pkg/payment/stripe"
	"github.com/redis/go-redis/v9"
	stripego "github.com/stripe/stripe-go/v81"
)

// Closing an order restores plan stock. Renewals and traffic resets reference a
// plan but never take stock from it, so they must not be treated as reserving
// ones - doing so inflated plan inventory every time such an order was closed.
func TestReservesPlanInventoryOnlyForNewSubscriptionPurchases(t *testing.T) {
	tests := []struct {
		name    string
		order   *order.Order
		reserve bool
	}{
		{
			name:    "new subscription purchase reserves stock",
			order:   &order.Order{Type: order.TypeSubscribe, SubscribeId: 7},
			reserve: true,
		},
		{
			name:    "renewal does not reserve stock",
			order:   &order.Order{Type: order.TypeRenewal, SubscribeId: 7},
			reserve: false,
		},
		{
			name:    "traffic reset does not reserve stock",
			order:   &order.Order{Type: order.TypeResetTraffic, SubscribeId: 7},
			reserve: false,
		},
		{
			name:    "wallet recharge does not reserve stock",
			order:   &order.Order{Type: order.TypeRecharge, SubscribeId: 7},
			reserve: false,
		},
		{
			name:    "purchase without a plan reserves nothing",
			order:   &order.Order{Type: order.TypeSubscribe},
			reserve: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reservesPlanInventory(tt.order); got != tt.reserve {
				t.Fatalf("reservesPlanInventory(%+v) = %v, want %v", tt.order, got, tt.reserve)
			}
		})
	}
}

type closeOrders struct {
	order.Model
	current order.Order
}

func (model *closeOrders) FindOneByOrderNo(context.Context, string) (*order.Order, error) {
	current := model.current
	return &current, nil
}

func (model *closeOrders) FindOneByOrderNoForUpdate(ctx context.Context, number string) (*order.Order, error) {
	return model.FindOneByOrderNo(ctx, number)
}

func (model *closeOrders) ClosePendingOrder(context.Context, string) (bool, error) {
	if model.current.Status != order.StatusPending {
		return false, nil
	}
	model.current.Status = order.StatusClosed
	return true, nil
}

// ClaimPaymentSession mirrors the real transition: only a pending order with no
// conflicting trade number accepts a recovered Session.
func (model *closeOrders) ClaimPaymentSession(_ context.Context, _ string, tradeNo, _ string) (bool, error) {
	if model.current.Status != order.StatusPending {
		return false, nil
	}
	if model.current.TradeNo != "" && model.current.TradeNo != tradeNo {
		return false, nil
	}
	model.current.TradeNo = tradeNo
	return true, nil
}

type closeWallets struct {
	wallet.Model
	current wallet.Wallet
}

func (model *closeWallets) FindOneForUpdate(context.Context, int64) (*wallet.Wallet, error) {
	current := model.current
	return &current, nil
}

func (model *closeWallets) UpdateBalanceFields(_ context.Context, current *wallet.Wallet) error {
	model.current = *current
	return nil
}

type closePlans struct {
	subscribe.Model
	restored int
}

type closeCoupons struct {
	coupon.Model
	released int
}

func (model *closeCoupons) ReleaseUsage(context.Context, string) error {
	model.released++
	return nil
}

func (model *closePlans) RestoreInventory(context.Context, int64) error {
	model.restored++
	return nil
}

type closePayments struct {
	payment.Model
	method   payment.Payment
	findErr  error
	nilMatch bool
}

func (model *closePayments) FindOne(context.Context, int64) (*payment.Payment, error) {
	if model.findErr != nil {
		return nil, model.findErr
	}
	if model.nilMatch {
		return nil, nil
	}
	return &model.method, nil
}

type closeLogs struct {
	log.Model
	writes    int
	insertErr error
}

func (model *closeLogs) Insert(context.Context, *log.SystemLog) error {
	if model.insertErr != nil {
		return model.insertErr
	}
	model.writes++
	return nil
}

type closeStore struct {
	repository.Store
	orders   closeOrders
	wallets  closeWallets
	plans    closePlans
	payments closePayments
	logs     closeLogs
	coupons  closeCoupons
}

func (store *closeStore) Order() order.Model         { return &store.orders }
func (store *closeStore) Wallet() wallet.Model       { return &store.wallets }
func (store *closeStore) Subscribe() subscribe.Model { return &store.plans }
func (store *closeStore) Payment() payment.Model     { return &store.payments }
func (store *closeStore) Log() log.Model             { return &store.logs }
func (store *closeStore) Coupon() coupon.Model       { return &store.coupons }

func (store *closeStore) InTx(_ context.Context, action func(repository.Store) error) error {
	current, funds, restored, logs := store.orders.current, store.wallets.current, store.plans.restored, store.logs.writes
	released := store.coupons.released
	if err := action(store); err != nil {
		store.orders.current, store.wallets.current, store.plans.restored, store.logs.writes = current, funds, restored, logs
		store.coupons.released = released
		return err
	}
	return nil
}

func TestCloseReturnsGiftAndInventoryOnceAfterRetry(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	store := &closeStore{
		orders:  closeOrders{current: order.Order{OrderNo: "cancel", Status: order.StatusPending, Type: order.TypeSubscribe, Method: "balance", UserId: 7, SubscribeId: 9, GiftAmount: 50, Coupon: "SAVE", CouponReserved: true}},
		wallets: closeWallets{current: wallet.Wallet{UserId: 7, GiftAmount: 10, Balance: 20}},
	}
	service := &svc.ServiceContext{Store: store, Redis: client}
	store.logs.insertErr = errors.New("audit unavailable")
	if err := NewCloseOrderLogic(context.Background(), service).CloseOrder(&types.CloseOrderRequest{OrderNo: "cancel"}); err == nil {
		t.Fatal("failed refund audit was acknowledged")
	}
	if store.orders.current.Status != order.StatusPending || store.wallets.current.GiftAmount != 10 || store.plans.restored != 0 || store.coupons.released != 0 {
		t.Fatal("failed close partially released funds, coupon or inventory")
	}
	store.logs.insertErr = nil
	for attempt := 0; attempt < 2; attempt++ {
		if err := NewCloseOrderLogic(context.Background(), service).CloseOrder(&types.CloseOrderRequest{OrderNo: "cancel"}); err != nil {
			t.Fatal(err)
		}
	}
	if store.orders.current.Status != order.StatusClosed || store.wallets.current.GiftAmount != 60 || store.wallets.current.Balance != 20 || store.plans.restored != 1 || store.logs.writes != 1 || store.coupons.released != 1 {
		t.Fatal("repeated close released funds, coupon or inventory more than once")
	}
}

func TestConfirmationPaymentRejectsMissingOrInvalidProviderConfiguration(t *testing.T) {
	lookupErr := errors.New("payment lookup unavailable")
	for _, tc := range []struct {
		name     string
		method   string
		findErr  error
		nilMatch bool
		config   string
	}{
		{name: "lookup failure", method: StripeAlipay, findErr: lookupErr},
		{name: "missing configuration", method: StripeAlipay, nilMatch: true},
		{name: "unsupported method", method: "unknown", config: `{}`},
		{name: "invalid Alipay configuration", method: AlipayF2f, config: `{`},
		{name: "invalid Alipay Plus configuration", method: AlipayPlus, config: `{`},
		{name: "invalid Stripe configuration", method: StripeWeChatPay, config: `{`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &closeStore{payments: closePayments{
				method:   payment.Payment{Config: tc.config},
				findErr:  tc.findErr,
				nilMatch: tc.nilMatch,
			}}
			logic := NewCloseOrderLogic(context.Background(), &svc.ServiceContext{Store: store})
			if got := logic.confirmationPayment(&order.Order{Method: tc.method, PaymentId: 1, TradeNo: "trade"}); got {
				t.Fatal("confirmationPayment accepted an unverifiable payment")
			}
		})
	}
}

func TestConfirmationPaymentQueriesStripeProvider(t *testing.T) {
	for _, paid := range []bool{false, true} {
		status := "unpaid"
		if paid {
			status = "paid"
		}
		t.Run(status, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.Path != "/v1/checkout/sessions/cs_confirmation" {
					t.Errorf("Stripe request path = %s", request.URL.Path)
				}
				writer.Header().Set("Content-Type", "application/json")
				_, _ = writer.Write([]byte(`{"id":"cs_confirmation","client_reference_id":"close-order","payment_status":"` + status + `"}`))
			}))
			defer server.Close()
			previous := stripego.GetBackend(stripego.APIBackend)
			stripego.SetBackend(stripego.APIBackend, stripego.GetBackendWithConfig(stripego.APIBackend, &stripego.BackendConfig{
				URL:               stripego.String(server.URL),
				HTTPClient:        server.Client(),
				MaxNetworkRetries: stripego.Int64(0),
			}))
			t.Cleanup(func() { stripego.SetBackend(stripego.APIBackend, previous) })

			store := &closeStore{payments: closePayments{method: payment.Payment{Config: `{"secret_key":"fixture"}`}}}
			logic := NewCloseOrderLogic(context.Background(), &svc.ServiceContext{Store: store})
			got := logic.confirmationPayment(&order.Order{Method: StripeAlipay, PaymentId: 1, TradeNo: "cs_confirmation"})
			if got != paid {
				t.Fatalf("confirmationPayment() = %v, want %v", got, paid)
			}
		})
	}
}

// A checkout can reach Stripe without its Session ID being stored, leaving an
// order with no trade number. The close then has to look the Session up, and
// an order with no Session at all must not be closed while Stripe could still
// be holding one the lookup cannot see. Stripe expires every Session within a
// bounded lifetime, so past that point nothing can be paid and closing is safe.
func TestCloseWaitsForUnconfirmedStripeCheckoutUntilItCannotBePaid(t *testing.T) {
	stripeSessionServer := func(t *testing.T, body string) {
		t.Helper()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(server.Close)
		stripego.SetBackend(stripego.APIBackend, stripego.GetBackendWithConfig(stripego.APIBackend, &stripego.BackendConfig{
			URL: stripego.String(server.URL), HTTPClient: server.Client(), MaxNetworkRetries: stripego.Int64(0),
		}))
	}
	noSession := func(t *testing.T) { stripeSessionServer(t, `{"object":"list","data":[],"has_more":false}`) }

	newService := func(t *testing.T, createdAt time.Time) *svc.ServiceContext {
		t.Helper()
		server := miniredis.RunT(t)
		client := redis.NewClient(&redis.Options{Addr: server.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		return &svc.ServiceContext{Redis: client, Store: &closeStore{
			orders: closeOrders{current: order.Order{
				OrderNo: "unconfirmed", Status: order.StatusPending, Method: "Stripe", PaymentId: 7,
				PaymentAmount: 1000, PaymentCurrency: "USD", CreatedAt: createdAt,
			}},
			payments: closePayments{method: payment.Payment{Id: 7, Platform: "Stripe", Config: `{"secret_key":"test"}`}},
		}}
	}

	t.Run("recent order keeps waiting", func(t *testing.T) {
		noSession(t)
		service := newService(t, time.Now().Add(-time.Hour))
		err := NewCloseOrderLogic(context.Background(), service).ExpireOrder(&types.CloseOrderRequest{OrderNo: "unconfirmed"})
		if !errors.Is(err, ErrClosePending) {
			t.Fatalf("close of an order Stripe may still hold a Session for = %v, want ErrClosePending", err)
		}
		if current := service.Store.(*closeStore).orders.current; current.Status != order.StatusPending {
			t.Fatalf("order was closed while its Session could still be payable: %d", current.Status)
		}
	})

	t.Run("order older than any Session lifetime is closed", func(t *testing.T) {
		noSession(t)
		service := newService(t, time.Now().Add(-stripe.MaxCheckoutLifetime-time.Hour))
		if err := NewCloseOrderLogic(context.Background(), service).ExpireOrder(&types.CloseOrderRequest{OrderNo: "unconfirmed"}); err != nil {
			t.Fatalf("close of an order nothing can pay any more = %v", err)
		}
		if current := service.Store.(*closeStore).orders.current; current.Status != order.StatusClosed {
			t.Fatalf("order status = %d, want closed", current.Status)
		}
	})

	// The age rule closes an order without asking Stripe to expire anything, so
	// it is only sound while no checkout can start in the middle of it: the
	// order is still pending, and a checkout could otherwise open a fresh,
	// payable Session after the lookup came back empty. The checkout lock the
	// close holds for its whole run is what rules that out.
	t.Run("a checkout cannot start while the age rule is closing the order", func(t *testing.T) {
		noSession(t)
		service := newService(t, time.Now().Add(-stripe.MaxCheckoutLifetime-time.Hour))
		done := make(chan error, 1)
		go func() {
			done <- NewCloseOrderLogic(context.Background(), service).ExpireOrder(&types.CloseOrderRequest{OrderNo: "unconfirmed"})
		}()
		// Give the close a moment to take the order lock before the checkout runs.
		time.Sleep(50 * time.Millisecond)
		_, err := portal.NewPurchaseCheckoutLogic(context.Background(), service).PurchaseCheckout(&types.CheckoutOrderRequest{OrderNo: "unconfirmed"})
		// The checkout is refused either way: by the lock while the close is
		// still running, or by the closed status once it has finished.
		if err == nil {
			t.Fatal("checkout opened a payable Session for an order the age rule closes")
		}
		if !strings.Contains(err.Error(), "already being processed") && !strings.Contains(err.Error(), "order status error") {
			t.Fatalf("checkout during an age-based close = %v, want the lock or status refusal", err)
		}
		if err := <-done; err != nil {
			t.Fatalf("close of an order nothing can pay any more = %v", err)
		}
		if current := service.Store.(*closeStore).orders.current; current.Status != order.StatusClosed {
			t.Fatalf("order status = %d, want closed", current.Status)
		}
	})

	t.Run("a Session Stripe still holds keeps the order open", func(t *testing.T) {
		// One server answers every Stripe call, so the path each request takes
		// is visible instead of depending on which backend was registered last.
		canceled := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/v1/checkout/sessions":
				_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"cs_unconfirmed","client_reference_id":"unconfirmed","status":"open","payment_status":"unpaid","amount_total":1000,"currency":"usd"}],"has_more":false}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v1/checkout/sessions/cs_unconfirmed":
				_, _ = w.Write([]byte(`{"id":"cs_unconfirmed","client_reference_id":"unconfirmed","status":"open","payment_status":"unpaid","amount_total":1000,"currency":"usd"}`))
			case r.Method == http.MethodPost && r.URL.Path == "/v1/checkout/sessions/cs_unconfirmed/expire":
				canceled = true
				_, _ = w.Write([]byte(`{"id":"cs_unconfirmed","status":"expired"}`))
			default:
				t.Errorf("unexpected Stripe request %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()
		stripego.SetBackend(stripego.APIBackend, stripego.GetBackendWithConfig(stripego.APIBackend, &stripego.BackendConfig{
			URL: stripego.String(server.URL), HTTPClient: server.Client(), MaxNetworkRetries: stripego.Int64(0),
		}))
		service := newService(t, time.Now().Add(-stripe.MaxCheckoutLifetime-time.Hour))
		if err := NewCloseOrderLogic(context.Background(), service).ExpireOrder(&types.CloseOrderRequest{OrderNo: "unconfirmed"}); err != nil {
			t.Fatalf("close of an order with a recovered Session = %v", err)
		}
		// A Session Stripe still reports as open is expired first, so the
		// customer can no longer pay for the order that is being closed.
		if !canceled {
			t.Fatalf("order was closed without expiring its Checkout Session (status %d)", service.Store.(*closeStore).orders.current.Status)
		}
		if current := service.Store.(*closeStore).orders.current; current.Status != order.StatusClosed {
			t.Fatalf("order status = %d, want closed", current.Status)
		}
	})
}

func TestEPayCloseRequiresConfirmedUnpaidStateForExpiry(t *testing.T) {
	for _, test := range []struct {
		name, response string
		expiry         bool
		age            time.Duration
		wantErr        bool
	}{
		{"unavailable expiry", `{"code":-1}`, true, time.Hour, true},
		{"unavailable explicit", `{"code":-1}`, false, time.Hour, false},
		{"unpaid too young", `{"code":1,"pid":"1001","out_trade_no":"cancel","status":0}`, true, 20 * time.Minute, true},
		{"unpaid expired", `{"code":1,"pid":"1001","out_trade_no":"cancel","status":0}`, true, time.Hour, false},
		{"unknown status", `{"code":1,"pid":"1001","out_trade_no":"cancel","status":2}`, true, time.Hour, true},
		{"wrong order", `{"code":1,"pid":"1001","out_trade_no":"other","status":0}`, true, time.Hour, true},
		{"wrong merchant", `{"code":1,"pid":"other","out_trade_no":"cancel","status":0}`, true, time.Hour, true},
		{"paid without type", `{"code":1,"pid":"1001","out_trade_no":"cancel","status":1}`, false, time.Hour, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			gateway := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { _, _ = writer.Write([]byte(test.response)) }))
			defer gateway.Close()
			config, err := json.Marshal(payment.EPayConfig{Pid: "1001", Key: "secret", Url: gateway.URL, Type: "alipay"})
			if err != nil {
				t.Fatal(err)
			}
			store := &closeStore{payments: closePayments{method: payment.Payment{Config: string(config)}}}
			logic := NewCloseOrderLogic(context.Background(), &svc.ServiceContext{Store: store})
			logic.expiry = test.expiry
			err = logic.closeGateway(&order.Order{OrderNo: "cancel", Method: "EPay", CreatedAt: time.Now().Add(-test.age)})
			if (err != nil) != test.wantErr {
				t.Fatalf("close error = %v; want error %t", err, test.wantErr)
			}
		})
	}
}

func TestCloseGatewayRejectsUnverifiablePaymentConfiguration(t *testing.T) {
	lookupErr := errors.New("payment lookup unavailable")
	for _, tc := range []struct {
		name    string
		method  string
		config  string
		trade   string
		findErr error
		wantErr bool
	}{
		{name: "balance is already settled", method: "balance", wantErr: false},
		{name: "unstarted Stripe checkout", method: "Stripe", wantErr: false},
		{name: "payment lookup failure", method: "Stripe", trade: "cs_fixture", findErr: lookupErr, wantErr: true},
		{name: "missing payment method", method: "Stripe", trade: "cs_fixture", wantErr: true},
		{name: "invalid Stripe configuration", method: "Stripe", config: "{", trade: "cs_fixture", wantErr: true},
		{name: "invalid Alipay configuration", method: "AlipayF2F", config: "{", wantErr: true},
		{name: "invalid Alipay Plus configuration", method: "AlipayPlus", config: "{", wantErr: true},
		{name: "invalid Cryptomus configuration", method: "Cryptomus", config: "{", trade: "invoice", wantErr: true},
		{name: "invalid EPay configuration", method: "EPay", config: "{", wantErr: true},
		{name: "invalid CryptoSaaS configuration", method: "CryptoSaaS", config: "{", wantErr: true},
		{name: "unsupported platform", method: "unknown", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &closeStore{payments: closePayments{method: payment.Payment{Config: tc.config}, findErr: tc.findErr, nilMatch: tc.name == "missing payment method"}}
			logic := NewCloseOrderLogic(context.Background(), &svc.ServiceContext{Store: store})
			err := logic.closeGateway(&order.Order{OrderNo: "close-fixture", Method: tc.method, TradeNo: tc.trade})
			if (err != nil) != tc.wantErr {
				t.Fatalf("closeGateway error = %v, want error %t", err, tc.wantErr)
			}
			if tc.findErr != nil && !errors.Is(err, tc.findErr) {
				t.Fatalf("closeGateway error = %v, want %v", err, tc.findErr)
			}
		})
	}
}
