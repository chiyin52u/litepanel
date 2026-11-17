package dockerx

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/docker/docker/api/types/container"
)

type Upstream struct {
	Name  string   `json:"name"`
	Image string   `json:"image"`
	IPs   []string `json:"ips"`
	Ports []string `json:"ports"`
}

func (s *Service) Upstreams(ctx context.Context) ([]Upstream, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	items, err := cli.ContainerList(ctx, container.ListOptions{})
	if err != nil {
		return nil, s.wrap(err)
	}
	out := make([]Upstream, 0, len(items))
	for _, item := range items {
		if string(item.State) != "running" {
			continue
		}
		name := ""
		if len(item.Names) > 0 {
			name = strings.TrimPrefix(item.Names[0], "/")
		}
		ins, err := cli.ContainerInspect(ctx, item.ID)
		if err != nil {
			continue
		}
		ips := make([]string, 0)
		if ins.NetworkSettings != nil {
			for _, endpoint := range ins.NetworkSettings.Networks {
				if endpoint != nil && endpoint.IPAddress != "" {
					ips = append(ips, endpoint.IPAddress)
				}
			}
		}
		sort.Strings(ips)
		ports := make([]string, 0)
		seen := map[string]bool{}
		for _, port := range item.Ports {
			label := strconv.Itoa(int(port.PrivatePort))
			if port.Type != "" {
				label += "/" + port.Type
			}
			if seen[label] {
				continue
			}
			seen[label] = true
			ports = append(ports, label)
		}
		out = append(out, Upstream{Name: name, Image: item.Image, IPs: ips, Ports: ports})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
