package config

import (
	"fmt"
	"time"

	"github.com/caarlos0/env/v11"
)

type Config struct {
	Server struct {
		Port         string        `env:"SERVER_PORT" envDefault:"8080"`
		ReadTimeout  time.Duration `env:"SERVER_READ_TIMEOUT" envDefault:"10s"`
		WriteTimeout time.Duration `env:"SERVER_WRITE_TIMEOUT" envDefault:"10s"`
	}
	Database struct {
		Host     string `env:"DB_HOST" envDefault:"localhost"`
		Port     string `env:"DB_PORT" envDefault:"3306"`
		User     string `env:"DB_USER" envDefault:"buildflow"`
		Password string `env:"DB_PASSWORD" envDefault:""`
		Name     string `env:"DB_NAME" envDefault:"buildflow"`
	}
	JWT struct {
		Secret     string        `env:"JWT_SECRET" envDefault:""`
		AccessTTL  time.Duration `env:"JWT_ACCESS_TTL" envDefault:"15m"`
		RefreshTTL time.Duration `env:"JWT_REFRESH_TTL" envDefault:"7d"`
	}
}

func Load() (*Config, error) {
	var cfg Config
	if err := env.Parse(&cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}
	return &cfg, nil
}
