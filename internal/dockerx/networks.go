package dockerx

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
)

const PanelNetwork = "litepanel"

type Network struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Scope      string `json:"scope"`
	Subnet     string `json:"subnet"`
	Gateway    string `json:"gateway"`
	Internal   bool   `json:"internal"`
	Containers int    `json:"containers"`
}

type NetworkSpec struct {
	Name    string
	Driver  string
	Subnet  string
	Gateway string
}

func (s *Service) ListNetworks(ctx context.Context) ([]Network, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	items, err := cli.NetworkList(ctx, network.ListOptions{})
	if err != nil {
		return nil, s.wrap(err)
	}
	out := make([]Network, 0, len(items))
	for _, item := range items {
		n := Network{
			ID:         item.ID,
			Name:       item.Name,
			Driver:     item.Driver,
			Scope:      item.Scope,
			Internal:   item.Internal,
			Containers: len(item.Containers),
		}
		if len(item.IPAM.Config) > 0 {
			n.Subnet = item.IPAM.Config[0].Subnet
			n.Gateway = item.IPAM.Config[0].Gateway
		}
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *Service) CreateNetwork(ctx context.Context, spec NetworkSpec) (string, error) {
	if !ValidName(spec.Name) {
		return "", fmt.Errorf("网络名称只允许字母、数字、点、下划线和中横线")
	}
	driver := spec.Driver
	if driver == "" {
		driver = "bridge"
	}
	switch driver {
	case "bridge", "macvlan", "ipvlan":
	default:
		return "", fmt.Errorf("驱动只支持 bridge、macvlan、ipvlan")
	}
	if err := ParseSubnet(spec.Subnet, spec.Gateway); err != nil {
		return "", err
	}
	opts := network.CreateOptions{Driver: driver}
	if spec.Subnet != "" {
		opts.IPAM = &network.IPAM{Config: []network.IPAMConfig{{
			Subnet:  spec.Subnet,
			Gateway: spec.Gateway,
		}}}
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return "", err
	}
	resp, err := cli.NetworkCreate(ctx, spec.Name, opts)
	if err != nil {
		return "", s.wrap(err)
	}
	return resp.ID, nil
}

func (s *Service) EnsureNetwork(ctx context.Context, name string) error {
	if !ValidName(name) {
		return fmt.Errorf("网络名称不合法")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	if _, err := cli.NetworkInspect(ctx, name, network.InspectOptions{}); err == nil {
		return nil
	} else if !client.IsErrNotFound(err) && !strings.Contains(strings.ToLower(err.Error()), "not found") {
		return s.wrap(err)
	}
	_, err = s.CreateNetwork(ctx, NetworkSpec{Name: name, Driver: "bridge"})
	return err
}

func (s *Service) ConnectNetwork(ctx context.Context, networkName, containerID string) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	err = cli.NetworkConnect(ctx, networkName, containerID, &network.EndpointSettings{})
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "already exists") || strings.Contains(msg, "already attached") {
			return nil
		}
		return s.wrap(err)
	}
	return nil
}

func (s *Service) RemoveNetwork(ctx context.Context, id string) error {
	if id == "bridge" || id == "host" || id == "none" || id == "nat" || id == "litepanel" {
		return fmt.Errorf("这个网络不能删除")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	if ins, ierr := cli.NetworkInspect(ctx, id, network.InspectOptions{}); ierr == nil && ins.Name == "litepanel" {
		return fmt.Errorf("统一网络不能删除")
	}
	return s.wrap(cli.NetworkRemove(ctx, id))
}
