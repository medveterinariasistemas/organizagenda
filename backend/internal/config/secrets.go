package config

import (
	"errors"
	"io"
	"net/url"
	"os"
	"strings"
)

// Secret accepts either an environment value or a private file, never both.
func Secret(name string) (string, error) {
	value, file := os.Getenv(name), os.Getenv(name+"_FILE")
	if (value == "") == (file == "") {
		return "", errors.New("set exactly one of " + name + " or " + name + "_FILE")
	}
	if file != "" {
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
			return "", errors.New("secret file must be regular with private permissions")
		}
		f, err := os.Open(file)
		if err != nil {
			return "", errors.New("cannot open secret file")
		}
		defer f.Close()
		info, err = f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
			return "", errors.New("secret file must be regular with private permissions")
		}
		const maximum = 64 * 1024
		data, err := io.ReadAll(io.LimitReader(f, maximum+1))
		if err != nil || len(data) > maximum {
			return "", errors.New("cannot read secret file (maximum 64 KiB)")
		}
		value = strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	}
	if value == "" || strings.ContainsAny(value, "\r\n\x00") {
		return "", errors.New("secret must be a nonempty single line")
	}
	return value, nil
}

func DatabaseURL() (string, error) {
	value, err := Secret("DATABASE_URL")
	if err != nil {
		return "", err
	}
	database, err := url.Parse(value)
	if err != nil || (database.Scheme != "postgres" && database.Scheme != "postgresql") || database.Host == "" {
		return "", errors.New("DATABASE_URL must be a PostgreSQL connection URL")
	}
	return value, nil
}
