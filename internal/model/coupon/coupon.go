package coupon

import "time"

type Coupon struct {
	Id                 int64
	Name               string
	Code               string
	Count              int64
	Type               uint8
	Discount           int64
	StartTime          int64
	ExpireTime         int64
	RegistrationCutoff *int64 // Unix milliseconds; nil leaves it unchanged on update, zero removes the limit.
	UserLimit          int64
	Subscribe          string
	UsedCount          int64
	Enable             *bool
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

func (c *Coupon) IsEnabled() bool {
	return c != nil && c.Enable != nil && *c.Enable
}

func (c *Coupon) AllowsRegistration(registeredAt time.Time) bool {
	return c.RegistrationCutoff == nil || *c.RegistrationCutoff == 0 ||
		(!registeredAt.IsZero() && *c.RegistrationCutoff >= minimumRegistrationCutoff(registeredAt))
}

func minimumRegistrationCutoff(registeredAt time.Time) int64 {
	millis := registeredAt.UnixMilli()
	// Round up so a registration just after the cutoff never qualifies.
	if registeredAt.After(time.UnixMilli(millis)) {
		millis++
	}
	return millis
}

// The editor sends milliseconds, while earlier integrations stored Unix seconds.
const millisecondTimestampFloor int64 = 100_000_000_000

func (c *Coupon) ReservableAt(now time.Time) bool {
	clock := func(timestamp int64) int64 {
		if timestamp >= millisecondTimestampFloor {
			return now.UnixMilli()
		}
		return now.Unix()
	}
	return c.IsEnabled() && c.StartTime <= clock(c.StartTime) && (c.ExpireTime <= 0 || c.ExpireTime >= clock(c.ExpireTime))
}
