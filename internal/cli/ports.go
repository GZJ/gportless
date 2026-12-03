package cli

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"net"
	"strconv"
	"strings"
	"syscall"

	"github.com/GZJ/gportless/client"
	"github.com/GZJ/gportless/internal/config"
)

func portPolicy(p config.Ports, o options) (config.Ports, error) {
	if o["--stable-port"] != "" {
		p.Strategy = "stable"
	}
	if raw := o["--port-range"]; raw != "" {
		left, right, ok := strings.Cut(raw, "-")
		lo, e1 := port(left)
		hi, e2 := port(right)
		if !ok || e1 != nil || e2 != nil {
			return p, fmt.Errorf("expected --port-range MIN-MAX")
		}
		p.Min, p.Max = lo, hi
	}
	return p, p.Validate()
}

func reservePort(ctx context.Context, api *client.Client, r client.Route, p config.Ports) (*client.Lease, error) {
	start, count := 0, 1
	if r.Port == 0 && (p.Min != 0 || p.Strategy == "stable") {
		if p.Min == 0 {
			p.Min, p.Max = 49152, 65535
		}
		count = p.Max - p.Min + 1
		if p.Strategy == "stable" {
			h := fnv.New32a()
			h.Write([]byte(strings.ToLower(r.Hostname)))
			start = int(h.Sum32() % uint32(count))
		} else {
			start = rand.IntN(count)
		}
	}
	for i := 0; i < count; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n := r.Port
		if r.Port == 0 && p.Min != 0 {
			n = p.Min + (start+i)%count
		}
		l, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(n)))
		if err != nil {
			if count > 1 && (errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, syscall.EACCES)) {
				continue
			}
			return nil, err
		}
		request := r
		request.Port = l.Addr().(*net.TCPAddr).Port
		lease, err := api.Reserve(ctx, request)
		l.Close()
		var problem *client.APIError
		if count > 1 && errors.As(err, &problem) && problem.Code == "port_in_use" {
			continue
		}
		return lease, err
	}
	return nil, fmt.Errorf("no available backend port in %d-%d", p.Min, p.Max)
}
