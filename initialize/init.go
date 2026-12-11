package initialize

import (
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/logging"
)

func StartInitSystemConfig(svc *svc.ServiceContext) {
	Migrate(svc)
	restoreSentry(svc)
	Site(svc)
	NodeSecret(svc)
	Node(svc)
	Email(svc)
	Device(svc)
	Invite(svc)
	Verify(svc)
	Subscribe(svc)
	Register(svc)
	Mobile(svc)
	Currency(svc)
	if !svc.Config.Debug {
		if err := Telegram(svc); err != nil {
			logging.NamedLogger(logging.ModuleTelegram).Warn("telegram initialization failed", logging.Err(err))
		}
	}
}
