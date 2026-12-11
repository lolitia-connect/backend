package types

const (
	DeferCloseOrder        = "defer:order:close"
	ForthwithActivateOrder = "forthwith:order:activate"
	PublishOrderEvents     = "order:events:publish"
	CleanupOrderEvents     = "order:events:cleanup"
	RecoverStripeOrders    = "order:stripe:recover"
)

type (
	DeferCloseOrderPayload struct {
		OrderNo string `json:"order_no"`
		// Recheck counts how many times the deferred close already re-asked the
		// gateway, so a still-payable order stops polling instead of retrying
		// against the queue's failure budget.
		Recheck int `json:"recheck,omitempty"`
	}
	ForthwithActivateOrderPayload struct {
		OrderNo string `json:"order_no"`
	}
)
