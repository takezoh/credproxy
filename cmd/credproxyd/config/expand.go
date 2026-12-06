package config

import coreconfig "github.com/takezoh/credproxy/core/config"

// envFuncs holds injectable environment accessors for pure expansion.
type envFuncs struct {
	getenv func(string) string
	home   string
}

// expand is the package-facing wrapper around the pure expansion rule.
func expand(c Config, e envFuncs) (Config, error) {
	return coreconfig.Expand(c, e.getenv, e.home)
}
