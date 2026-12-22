package balrepl

import (
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ballerina-nutcracker/ballerina/platform/pal"
	"github.com/ballerina-nutcracker/ballerina/platform/palnative"
	"github.com/ballerina-nutcracker/ballerina/projects"
)

type config struct {
	platform *pal.Platform
	home     fs.FS
}

// Option configures a [Session].
type Option func(*config)

// WithPlatform sets the I/O, files, time and network of evaluated code. Its
// signal source is ignored.
func WithPlatform(p pal.Platform) Option {
	return func(c *config) { c.platform = &p }
}

func newConfig(opts []Option) (config, error) {
	var c config
	for _, opt := range opts {
		opt(&c)
	}
	if c.platform == nil {
		p, stopSignals := palnative.NewPlatform()
		stopSignals()
		c.platform = &p
	}
	dir := os.Getenv(projects.BallerinaEnvVar)
	if dir == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return config{}, err
		}
		dir = filepath.Join(userHome, projects.UserHomeDirName)
	}
	c.home = os.DirFS(dir)
	return c, nil
}
