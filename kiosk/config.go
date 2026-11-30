package kiosk

import (
	"errors"
	"fmt"
	"math"

	"github.com/BurntSushi/toml"
)

const defaultPort = 47800

type config struct {
	token    string
	port     int
	look     look
	warnings []configWarning // mistakes that a default stood in for
}

type configWarning struct {
	key     string
	problem error
}

func loadConfig(path string) (config, error) {
	c := config{port: defaultPort}
	// Into a map, because a struct's fields would match keys in any case.
	top := settings{}
	meta, err := toml.DecodeFile(path, &top.values)
	if err != nil {
		return config{}, fmt.Errorf("config %s: %w", path, err)
	}
	top.meta = &meta
	if err := errors.Join(top.read("token", &c.token), top.read("port", &c.port)); err != nil {
		return config{}, fmt.Errorf("config %s: %w", path, err)
	}
	if c.token == "" {
		return config{}, fmt.Errorf("config %s: token is missing", path)
	}
	if c.port < 1 || c.port > 65535 {
		return config{}, fmt.Errorf("config %s: port must be 1 to 65535", path)
	}
	c.loadLook(top)
	return c, nil
}

// loadLook has no fatal errors: in a file that is TOML, a mistake in how things
// look can't cost a Critical Alert.
func (c *config) loadLook(top settings) {
	c.look = defaultLook()

	cues := c.group(top, "cues")
	loadPair(c, cues, "cpu", &c.look.cues.cpu)
	loadPair(c, cues, "gpu", &c.look.cues.gpu)
	loadPair(c, cues, "gpu_hotspot", &c.look.cues.gpuHotspot)
	loadPair(c, cues, "liquid", &c.look.cues.liquid)
	loadPair(c, cues, "vrm", &c.look.cues.vrm)
	loadPair(c, cues, "ram", &c.look.cues.ram)
	loadPair(c, cues, "drives", &c.look.cues.drives)

	dials := c.group(top, "dials")
	loadPair(c, dials, "cpu", &c.look.dials.cpu)
	loadPair(c, dials, "gpu", &c.look.dials.gpu)
	loadPair(c, dials, "liquid", &c.look.dials.liquid)
}

func (c *config) warn(key string, problem error) {
	c.warnings = append(c.warnings, configWarning{key, problem})
}

// group is a top-level table. It has no settings if there's no such table.
func (c *config) group(top settings, key string) settings {
	g, err := top.table(key)
	if err != nil {
		c.warn(key, err)
	}
	return g
}

// loadPair sets a pair from the table called key in a group, or leaves both its
// numbers alone if they don't make a good one.
func loadPair[P interface{ load(settings) (P, error) }](c *config, group settings, key string, pair *P) {
	table, err := group.table(key)
	if err == nil {
		var loaded P
		if loaded, err = (*pair).load(table); err == nil {
			*pair = loaded
			return
		}
	}
	c.warn(table.key, err)
}

// load is l with the settings in a table.
func (l levels) load(table settings) (levels, error) {
	if err := errors.Join(table.number("warm", &l.warm), table.number("hot", &l.hot)); err != nil {
		return l, err
	}
	if l.warm > l.hot {
		return l, fmt.Errorf("warm (%v) is above hot (%v)", l.warm, l.hot)
	}
	return l, nil
}

// load is r with the settings in a table.
func (r dialRange) load(table settings) (dialRange, error) {
	if err := errors.Join(table.number("min", &r.min), table.number("max", &r.max)); err != nil {
		return r, err
	}
	if r.min >= r.max {
		return r, fmt.Errorf("min (%v) is not below max (%v)", r.min, r.max)
	}
	return r, nil
}

// settings is one table of the config.
type settings struct {
	meta   *toml.MetaData
	key    string // its full name; "" at the top
	values map[string]toml.Primitive
}

// read reads a setting. One that's missing leaves to alone.
func (s settings) read(key string, to any) error {
	v, ok := s.values[key]
	if !ok {
		return nil
	}
	if err := s.meta.PrimitiveDecode(v, to); err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	return nil
}

// table is the table called key. It has no settings if it's missing.
func (s settings) table(key string) (settings, error) {
	t := settings{meta: s.meta, key: key}
	if s.key != "" {
		t.key = s.key + "." + key
	}
	if _, ok := s.values[key]; !ok {
		return t, nil
	}
	// Some values that aren't a table read as no map, without an error.
	if err := s.read(key, &t.values); err != nil || t.values == nil {
		return t, errors.New("not a table")
	}
	return t, nil
}

func (s settings) number(key string, to *float64) error {
	n := *to
	if err := s.read(key, &n); err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return fmt.Errorf("%s is not a number", key)
	}
	*to = n
	return nil
}
