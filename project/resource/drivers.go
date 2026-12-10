package resource

import (
	"strings"

	"goforj.dev/str/v3"
)

// Instance describes a configured primitive instance for app metadata and tooling.
type Instance struct {
	Name      string `json:"name"`
	Driver    string `json:"driver"`
	IsDefault bool   `json:"is_default"`
}

// NormalizeCacheDriver reduces Cache driver aliases to their generated canonical names.
func NormalizeCacheDriver(v string) string {
	driver := str.Of(v).ToLower().TrimSpace().String()
	switch {
	case driver == "", driver == "-", driver == "nil", driver == "<nil>":
		return ""
	case driver == "dynamodb" || strings.Contains(driver, "dynamo"):
		return "dynamodb"
	case strings.Contains(driver, "postgres"):
		return "postgres"
	case strings.Contains(driver, "sqlite"):
		return "sqlite"
	case strings.Contains(driver, "mysql"):
		return "mysql"
	case strings.Contains(driver, "memcached"):
		return "memcached"
	case strings.Contains(driver, "redis"):
		return "redis"
	case strings.Contains(driver, "file"):
		return "file"
	case strings.Contains(driver, "null"):
		return "null"
	case strings.Contains(driver, "nats"):
		return "nats"
	case strings.Contains(driver, "sql"):
		return "sql"
	case strings.Contains(driver, "memory"), strings.Contains(driver, "inmem"), strings.Contains(driver, "in_memory"):
		return "memory"
	default:
		return driver
	}
}

// NormalizeQueueDriver reduces Queue driver aliases to their generated canonical names.
func NormalizeQueueDriver(v string) string {
	driver := str.Of(v).ToLower().TrimSpace().String()
	switch {
	case driver == "", driver == "-", driver == "nil", driver == "<nil>":
		return ""
	case strings.Contains(driver, "workerpool"):
		return "workerpool"
	case strings.Contains(driver, "redis"):
		return "redis"
	case strings.Contains(driver, "rabbit"):
		return "rabbitmq"
	case strings.Contains(driver, "sqlite"):
		return "sqlite"
	case strings.Contains(driver, "postgres"):
		return "postgres"
	case strings.Contains(driver, "mysql"):
		return "mysql"
	case strings.Contains(driver, "sqs"):
		return "sqs"
	case strings.Contains(driver, "nats"):
		return "nats"
	case strings.Contains(driver, "sync"):
		return "sync"
	case strings.Contains(driver, "null"):
		return "null"
	default:
		return driver
	}
}

// NormalizeStorageDriver reduces Storage driver aliases to their generated canonical names.
func NormalizeStorageDriver(v string) string {
	driver := str.Of(v).ToLower().TrimSpace().String()
	switch {
	case driver == "", driver == "-", driver == "nil", driver == "<nil>":
		return ""
	case strings.Contains(driver, "dropbox"):
		return "dropbox"
	case strings.Contains(driver, "rclone"):
		return "rclone"
	case strings.Contains(driver, "redis"):
		return "redis"
	case strings.Contains(driver, "local"):
		return "local"
	case strings.Contains(driver, "memory"):
		return "memory"
	case strings.Contains(driver, "sftp"):
		return "sftp"
	case strings.Contains(driver, "ftp"):
		return "ftp"
	case driver == "gcs" || strings.Contains(driver, "google"):
		return "gcs"
	case driver == "s3" || strings.Contains(driver, "minio"):
		return "s3"
	default:
		return driver
	}
}

// NormalizeDBDriver canonicalizes database driver names used by discovery and benchmarks.
func NormalizeDBDriver(v string) string {
	driver := str.Of(v).ToLower().TrimSpace().String()
	switch {
	case driver == "", driver == "-", driver == "db", driver == "nil", driver == "<nil>":
		return ""
	case driver == "postgresql" || driver == "pgx" || strings.Contains(driver, "postgres"):
		return "postgres"
	case driver == "sqlite3" || strings.Contains(driver, "sqlite"):
		return "sqlite"
	case driver == "mariadb" || strings.Contains(driver, "mysql"):
		return "mysql"
	default:
		return driver
	}
}
