package config

import (
	"errors"
	"net/url"
	"os"
	"time"
)

type Config struct {
	DatabaseURL string
	HTTPAddr    string
	Origin      string
	Environment string
}

func Load() (Config, error) {
	databaseURL, err := DatabaseURL()
	if err != nil {
		return Config{}, err
	}
	c := Config{
		DatabaseURL: databaseURL,
		HTTPAddr:    os.Getenv("HTTP_ADDR"),
		Origin:      os.Getenv("APP_ORIGIN"),
		Environment: os.Getenv("APP_ENV"),
	}
	if c.HTTPAddr == "" {
		c.HTTPAddr = "127.0.0.1:8080"
	}
	if c.Environment == "" {
		c.Environment = "development"
	}
	if c.Environment != "development" && c.Environment != "test" && c.Environment != "production" {
		return Config{}, errors.New("APP_ENV must be development, test or production")
	}
	origin, err := url.Parse(c.Origin)
	if err != nil || origin.Host == "" || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "" || (origin.Path != "" && origin.Path != "/") {
		return Config{}, errors.New("APP_ORIGIN must be an absolute origin without credentials, path or query")
	}
	if origin.Scheme != "https" && !(c.Environment != "production" && origin.Scheme == "http" && (origin.Hostname() == "localhost" || origin.Hostname() == "127.0.0.1")) {
		return Config{}, errors.New("APP_ORIGIN requires HTTPS; local HTTP is restricted to development and tests")
	}
	c.Origin = origin.Scheme + "://" + origin.Host
	return c, nil
}

const (
	ReadHeaderTimeout = 5 * time.Second
	ReadTimeout       = 15 * time.Second
	WriteTimeout      = 30 * time.Second
	IdleTimeout       = 60 * time.Second
	ShutdownTimeout   = 15 * time.Second
)
