package migrate

import (
	"embed"
	"fmt"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/mysql"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/perfect-panel/server/pkg/orm"
	"go.uber.org/zap"
)

//go:embed database/mysql/*.sql database/postgres/*.sql
var sqlFiles embed.FS
var NoChange = migrate.ErrNoChange

func Migrate(driver, dsn string) *migrate.Migrate {
	driver = orm.NormalizeDriver(driver)
	sourcePath := "database/mysql"
	databaseURL := dsn
	switch driver {
	case orm.DriverMySQL:
		databaseURL = ensureScheme(orm.DriverMySQL, dsn)
	case orm.DriverPostgres:
		sourcePath = "database/postgres"
		databaseURL = ensureScheme(orm.DriverPostgres, dsn)
	default:
		zap.S().Errorw("unsupported database driver", zap.String("driver", driver))
		panic(fmt.Errorf("unsupported database driver: %s", driver))
	}
	d, err := iofs.New(sqlFiles, sourcePath)
	if err != nil {
		zap.S().Errorw("iofs.new error", zap.String("err", err.Error()))
		panic(err)
	}
	client, err := migrate.NewWithSourceInstance("iofs", d, databaseURL)
	if err != nil {
		zap.S().Errorw("new with source instance error", zap.String("err", err.Error()))
		panic(err)
	}
	return client
}

func ensureScheme(driver, dsn string) string {
	if strings.Contains(dsn, "://") {
		return dsn
	}
	return fmt.Sprintf("%s://%s", driver, dsn)
}
