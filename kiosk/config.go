package kiosk

import (
	"fmt"

	"github.com/BurntSushi/toml"
)

const defaultPort = 47800

type config struct {
	Token string `toml:"token"`
	Port  int    `toml:"port"`
}

func loadConfig(path string) (config, error) {
	c := config{Port: defaultPort}
	if _, err := toml.DecodeFile(path, &c); err != nil {
		return config{}, fmt.Errorf("config %s: %w", path, err)
	}
	if c.Token == "" {
		return config{}, fmt.Errorf("config %s: token is missing", path)
	}
	if c.Port < 1 || c.Port > 65535 {
		return config{}, fmt.Errorf("config %s: port must be 1 to 65535", path)
	}
	return c, nil
}
