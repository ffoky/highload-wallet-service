package config

import (
	"fmt"
	"time"

	"github.com/ilyakaznacheev/cleanenv"
)

type App struct {
	StorageMode string `env:"STORAGE_MODE" env-default:"default"`
}

type Config struct {
	HTTP     HTTP
	Postgres Postgres
	App      App
}

type HTTP struct {
	Host           string        `env:"HTTP_HOST"            env-default:"0.0.0.0"`
	Port           string        `env:"HTTP_PORT"            env-default:"8080"`
	RequestTimeout time.Duration `env:"HTTP_REQUEST_TIMEOUT" env-default:"5s"`
	ReadTimeout    time.Duration `env:"HTTP_READ_TIMEOUT"    env-default:"10s"`
	WriteTimeout   time.Duration `env:"HTTP_WRITE_TIMEOUT"   env-default:"15s"`
	IdleTimeout    time.Duration `env:"HTTP_IDLE_TIMEOUT"    env-default:"60s"`
}

type Postgres struct {
	Host     string `env:"POSTGRES_HOST"     env-required:"true"`
	Port     string `env:"POSTGRES_PORT"     env-default:"5432"`
	User     string `env:"POSTGRES_USER"     env-required:"true"`
	Password string `env:"POSTGRES_PASSWORD" env-required:"true"`
	DB       string `env:"POSTGRES_DB"       env-required:"true"`
	MaxConns int32  `env:"POSTGRES_MAX_CONNS" env-default:"25"`
}

func (p Postgres) GetConnString() string {
	return fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		p.Host, p.Port, p.User, p.Password, p.DB,
	)
}

func Load(path string) (*Config, error) {
	var cfg Config
	if err := cleanenv.ReadConfig(path, &cfg); err != nil {
		if err = cleanenv.ReadEnv(&cfg); err != nil {
			return nil, fmt.Errorf("read config: %w", err)
		}
	}
	return &cfg, nil
}
