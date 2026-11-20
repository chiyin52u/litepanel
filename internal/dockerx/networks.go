package dockerx

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/docker/docker/api/types/container"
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

type NetworkMember struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	IPv4   string `json:"ipv4,omitempty"`
	IPv6   string `json:"ipv6,omitempty"`
	Mac    string `json:"mac,omitempty"`
	State  string `json:"state,omitempty"`
	Status string `json:"status,omitempty"`
	Image  string `json:"image,omitempty"`
}

type NetworkDetail struct {
	Network
	Created    string            `json:"created,omitempty"`
	EnableIPv6 bool              `json:"enableIPv6"`
	Attachable bool              `json:"attachable"`
	Options    map[string]string `json:"options,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
	IPRange    string            `json:"ipRange,omitempty"`
	Members    []NetworkMember   `json:"members"`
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
	counts, err := networkContainerCounts(ctx, cli)
	if err != nil {
		return nil, err
	}
	out := make([]Network, 0, len(items))
	for _, item := range items {
		n := Network{
			ID:         item.ID,
			Name:       item.Name,
			Driver:     item.Driver,
			Scope:      item.Scope,
			Internal:   item.Internal,
			Containers: counts[item.Name],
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

func networkContainerCounts(ctx context.Context, cli client.APIClient) (map[string]int, error) {
	list, err := cli.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, item := range list {
		if item.NetworkSettings == nil {
			continue
		}
		for name := range item.NetworkSettings.Networks {
			counts[name]++
		}
	}
	return counts, nil
}

func (s *Service) InspectNetwork(ctx context.Context, id string) (NetworkDetail, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return NetworkDetail{}, errEmpty("网络")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return NetworkDetail{}, err
	}
	ins, err := cli.NetworkInspect(ctx, id, network.InspectOptions{Verbose: true})
	if err != nil {
		if client.IsErrNotFound(err) || strings.Contains(strings.ToLower(err.Error()), "not found") {
			return NetworkDetail{}, fmt.Errorf("网络不存在")
		}
		return NetworkDetail{}, s.wrap(err)
	}
	detail := NetworkDetail{
		Network: Network{
			ID:       ins.ID,
			Name:     ins.Name,
			Driver:   ins.Driver,
			Scope:    ins.Scope,
			Internal: ins.Internal,
		},
		EnableIPv6: ins.EnableIPv6,
		Attachable: ins.Attachable,
		Options:    ins.Options,
		Labels:     ins.Labels,
		Members:    []NetworkMember{},
	}
	if !ins.Created.IsZero() {
		detail.Created = ins.Created.UTC().Format("2006-01-02T15:04:05Z")
	}
	if len(ins.IPAM.Config) > 0 {
		detail.Subnet = ins.IPAM.Config[0].Subnet
		detail.Gateway = ins.IPAM.Config[0].Gateway
		detail.IPRange = ins.IPAM.Config[0].IPRange
	}
	states := map[string]container.Summary{}
	if list, err := cli.ContainerList(ctx, container.ListOptions{All: true}); err == nil {
		for _, item := range list {
			states[item.ID] = item
			if len(item.ID) >= 12 {
				states[item.ID[:12]] = item
			}
		}
	}
	for cid, ep := range ins.Containers {
		member := NetworkMember{
			ID:   cid,
			Name: strings.TrimPrefix(ep.Name, "/"),
			IPv4: stripCIDR(ep.IPv4Address),
			IPv6: stripCIDR(ep.IPv6Address),
			Mac:  ep.MacAddress,
		}
		if item, ok := states[cid]; ok {
			if member.Name == "" && len(item.Names) > 0 {
				member.Name = strings.TrimPrefix(item.Names[0], "/")
			}
			member.State = string(item.State)
			member.Status = item.Status
			member.Image = item.Image
		} else if short, ok := states[shortID(cid)]; ok {
			if member.Name == "" && len(short.Names) > 0 {
				member.Name = strings.TrimPrefix(short.Names[0], "/")
			}
			member.State = string(short.State)
			member.Status = short.Status
			member.Image = short.Image
		}
		detail.Members = append(detail.Members, member)
	}
	sort.Slice(detail.Members, func(i, j int) bool { return detail.Members[i].Name < detail.Members[j].Name })
	detail.Containers = len(detail.Members)
	return detail, nil
}

func stripCIDR(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	if ip, _, err := net.ParseCIDR(addr); err == nil {
		return ip.String()
	}
	return addr
}

func shortID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) > 12 {
		return id[:12]
	}
	return id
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

func (s *Service) ConnectNetwork(ctx context.Context, networkName, containerID, ipv4 string) error {
	networkName = strings.TrimSpace(networkName)
	containerID = strings.TrimSpace(containerID)
	if networkName == "" {
		return errEmpty("网络")
	}
	if containerID == "" {
		return errEmpty("容器")
	}
	if networkName == "host" || networkName == "none" {
		return fmt.Errorf("不能把容器接到 host / none 网络")
	}
	ipv4 = strings.TrimSpace(ipv4)
	if ipv4 != "" {
		if ip := net.ParseIP(ipv4); ip == nil || ip.To4() == nil {
			return fmt.Errorf("IPv4 地址不合法")
		}
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	endpoint := &network.EndpointSettings{}
	if ipv4 != "" {
		endpoint.IPAMConfig = &network.EndpointIPAMConfig{IPv4Address: ipv4}
	}
	err = cli.NetworkConnect(ctx, networkName, containerID, endpoint)
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "already exists") || strings.Contains(msg, "already attached") {
			return nil
		}
		return s.wrap(err)
	}
	return nil
}

func (s *Service) DisconnectNetwork(ctx context.Context, networkName, containerID string, force bool) error {
	networkName = strings.TrimSpace(networkName)
	containerID = strings.TrimSpace(containerID)
	if networkName == "" {
		return errEmpty("网络")
	}
	if containerID == "" {
		return errEmpty("容器")
	}
	if networkName == "host" || networkName == "none" {
		return fmt.Errorf("不能从 host / none 网络断开")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	err = cli.NetworkDisconnect(ctx, networkName, containerID, force)
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "is not connected") || strings.Contains(msg, "not connected") {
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
