//go:build !darwin

package hostagent

import "errors"

// collectDarwin is never called on this platform. It exists so the Darwin
// implementation can stay behind a build tag without splitting Collect.
func (c *Collector) collectDarwin() (Stats, error) {
	return Stats{}, errors.New("hostagent: Darwin collector is not available")
}
