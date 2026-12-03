package config

import "fmt"

type Ports struct {
	Strategy string
	Min, Max int
}

func (p Ports) Validate() error {
	if p.Strategy != "" && p.Strategy != "stable" && p.Strategy != "random" {
		return fmt.Errorf("invalid port strategy %q", p.Strategy)
	}
	if p.Min != 0 || p.Max != 0 {
		if p.Min < 1 || p.Max > 65535 || p.Min > p.Max {
			return fmt.Errorf("invalid backend port range %d-%d", p.Min, p.Max)
		}
	}
	return nil
}
