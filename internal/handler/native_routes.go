package handler

import (
	"github.com/cloudwego/hertz/pkg/app/server"
	pluginHandler "github.com/perfect-panel/server/internal/handler/admin/plugin"
	edgeHandler "github.com/perfect-panel/server/internal/handler/edge"
	deviceHandler "github.com/perfect-panel/server/internal/handler/public/user/ws"
	serverHandler "github.com/perfect-panel/server/internal/handler/server"
	"github.com/perfect-panel/server/internal/middleware"
	"github.com/perfect-panel/server/internal/svc"
	"github.com/perfect-panel/server/pkg/hertzx"
)

func RegisterNativeHandlers(router *server.Hertz, serverCtx *svc.ServiceContext) {
	router.GET("/v1/app/ws/:userid/:identifier", hertzx.Wrap(middleware.AuthMiddleware(serverCtx)), hertzx.Wrap(deviceHandler.DeviceWsConnectHandler(serverCtx)))
	subscribePath := serverCtx.Config.Subscribe.SubscribePath
	if subscribePath == "" {
		subscribePath = "/v1/subscribe/config"
	}
	router.GET(subscribePath, SubscribeHandler(serverCtx))
	if serverCtx.Config.Subscribe.PanDomain {
		router.GET("/", PanDomainSubscribeHandler(serverCtx))
	}

	// Edge Manifest: private HMAC-authenticated contract for a trusted renderer.
	// It is registered only when explicitly enabled in the configuration.
	if serverCtx.Config.EdgeSubscribe.Enabled {
		router.GET("/api/edge/v1/manifest", edgeHandler.ManifestHandler(serverCtx))
	}

	serverGroup := router.Group("/v1/server", serverHandler.ServerMiddleware(serverCtx))
	serverGroup.GET("/config", serverHandler.GetServerConfigHandler(serverCtx))
	serverGroup.POST("/online", serverHandler.PushOnlineUsersHandler(serverCtx))
	serverGroup.POST("/push", serverHandler.ServerPushUserTrafficHandler(serverCtx))
	serverGroup.POST("/status", serverHandler.ServerPushStatusHandler(serverCtx))
	serverGroup.GET("/user", serverHandler.GetServerUserListHandler(serverCtx))
	serverGroup.GET("/alivelist", serverHandler.GetServerAliveListHandler(serverCtx))
	serverGroup.POST("/device", serverHandler.ClaimServerDeviceHandler(serverCtx))
	serverGroup.GET("/update/command", serverHandler.GetServerUpdateCommandHandler(serverCtx))
	serverGroup.GET("/update/events", serverHandler.StreamServerUpdateEventsHandler(serverCtx))
	serverGroup.GET("/downlink/events", serverHandler.StreamServerDownlinkEventsHandler(serverCtx))
	serverGroup.POST("/update/report", serverHandler.ReportServerUpdateStatusHandler(serverCtx))

	router.GET("/v2/server/:server_id", serverHandler.QueryServerProtocolConfigHandler(serverCtx))

	// Plugin admin routes
	pluginGroup := router.Group("/v1/admin/plugin")
	pluginGroup.Use(hertzx.Wrap(middleware.AuthMiddleware(serverCtx)))
	{
		pluginGroup.GET("/list", pluginHandler.ListHandler(serverCtx))
		pluginGroup.GET("/detail", pluginHandler.DetailHandler(serverCtx))
		pluginGroup.POST("/reload", pluginHandler.ReloadHandler(serverCtx))
		pluginGroup.POST("/enable", pluginHandler.EnableHandler(serverCtx))
		pluginGroup.POST("/disable", pluginHandler.DisableHandler(serverCtx))
	}

	pluginsGroup := router.Group("/v1/admin/plugins")
	pluginsGroup.Use(hertzx.Wrap(middleware.AuthMiddleware(serverCtx)))
	{
		pluginsGroup.GET("", pluginHandler.InstalledListHandler(serverCtx))
		pluginsGroup.GET("/", pluginHandler.InstalledListHandler(serverCtx))
		pluginsGroup.POST("/upload", pluginHandler.InstalledUploadHandler(serverCtx))
		pluginsGroup.POST("/reload-all", pluginHandler.InstalledReloadAllHandler(serverCtx))
		pluginsGroup.GET("/:name", pluginHandler.InstalledDetailHandler(serverCtx))
		pluginsGroup.POST("/:name/validate", pluginHandler.InstalledValidateHandler(serverCtx))
		pluginsGroup.GET("/:name/manifest", pluginHandler.InstalledManifestHandler(serverCtx))
		pluginsGroup.GET("/:name/routes", pluginHandler.InstalledRoutesHandler(serverCtx))
		pluginsGroup.GET("/:name/middlewares", pluginHandler.InstalledMiddlewareHandler(serverCtx))
		pluginsGroup.GET("/:name/events", pluginHandler.InstalledEventsHandler(serverCtx))
		pluginsGroup.GET("/:name/health", pluginHandler.InstalledHealthHandler(serverCtx))
		pluginsGroup.POST("/:name/enable", pluginHandler.InstalledActionHandler(serverCtx, "enable"))
		pluginsGroup.POST("/:name/disable", pluginHandler.InstalledActionHandler(serverCtx, "disable"))
		pluginsGroup.POST("/:name/reload", pluginHandler.InstalledActionHandler(serverCtx, "reload"))
		pluginsGroup.POST("/:name/restart", pluginHandler.InstalledActionHandler(serverCtx, "restart"))
	}
}
