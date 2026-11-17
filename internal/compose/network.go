package compose

import (
	"bytes"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

const sharedNetwork = "litepanel"

func builtinNetwork(name string) bool {
	switch name {
	case "bridge", "host", "none":
		return true
	default:
		return false
	}
}

// FixNetworks puts every service on the shared litepanel network so containers
// can reach each other by name. Docker's built-in bridge has no DNS and cannot
// be declared as a Compose network.
func FixNetworks(content string) (string, bool, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return "", false, fmt.Errorf("编排格式无法读取")
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return content, false, nil
	}
	root := doc.Content[0]
	services := mapValue(root, "services")
	if services == nil || services.Kind != yaml.MappingNode {
		return content, false, nil
	}
	changed := false
	needsShared := false
	for i := 0; i+1 < len(services.Content); i += 2 {
		svc := services.Content[i+1]
		if svc.Kind != yaml.MappingNode || mapValue(svc, "network_mode") != nil {
			continue
		}
		if ensureServiceNetwork(svc) {
			changed = true
			needsShared = true
		}
	}
	if deleteBuiltinNetworks(root) {
		changed = true
	}
	if needsShared && ensureShared(root) {
		changed = true
	}
	if !changed {
		return content, false, nil
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		_ = enc.Close()
		return "", false, fmt.Errorf("编排格式无法读取")
	}
	_ = enc.Close()
	return buf.String(), true, nil
}

func ensureServiceNetwork(svc *yaml.Node) bool {
	nets := mapValue(svc, "networks")
	if nets == nil {
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{scalar(sharedNetwork)}}
		appendMap(svc, "networks", seq)
		return true
	}
	switch nets.Kind {
	case yaml.SequenceNode:
		return ensureSequenceNetwork(nets)
	case yaml.MappingNode:
		changed := false
		for _, name := range []string{"bridge", "host", "none"} {
			if deleteMapKey(nets, name) {
				changed = true
			}
		}
		if mapValue(nets, sharedNetwork) == nil {
			appendMap(nets, sharedNetwork, &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"})
			changed = true
		}
		return changed
	default:
		return false
	}
}

func ensureSequenceNetwork(nets *yaml.Node) bool {
	var next []*yaml.Node
	seenShared := false
	changed := false
	for _, item := range nets.Content {
		name := networkItemName(item)
		if builtinNetwork(name) {
			changed = true
			continue
		}
		if name == sharedNetwork {
			seenShared = true
		}
		next = append(next, item)
	}
	if !seenShared {
		next = append([]*yaml.Node{scalar(sharedNetwork)}, next...)
		changed = true
	}
	if !changed {
		return false
	}
	nets.Content = next
	return true
}

func ensureShared(root *yaml.Node) bool {
	nets := mapValue(root, "networks")
	if nets == nil || nets.Kind != yaml.MappingNode {
		nets = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		appendMap(root, "networks", nets)
		appendMap(nets, sharedNetwork, sharedNetworkNode())
		return true
	}
	if mapValue(nets, sharedNetwork) != nil {
		return false
	}
	appendMap(nets, sharedNetwork, sharedNetworkNode())
	return true
}

func sharedNetworkNode() *yaml.Node {
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	flag := scalar("true")
	flag.Tag = "!!bool"
	appendMap(node, "external", flag)
	return node
}

func deleteBuiltinNetworks(root *yaml.Node) bool {
	nets := mapValue(root, "networks")
	if nets == nil || nets.Kind != yaml.MappingNode {
		return false
	}
	removed := false
	for _, name := range []string{"bridge", "host", "none"} {
		if deleteMapKey(nets, name) {
			removed = true
		}
	}
	if len(nets.Content) == 0 {
		deleteMapKey(root, "networks")
	}
	return removed
}

func networkItemName(node *yaml.Node) string {
	if node == nil {
		return ""
	}
	if node.Kind == yaml.ScalarNode {
		return strings.TrimSpace(node.Value)
	}
	if node.Kind == yaml.MappingNode && len(node.Content) >= 1 && node.Content[0].Kind == yaml.ScalarNode {
		return strings.TrimSpace(node.Content[0].Value)
	}
	return ""
}

func mapValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

func deleteMapKey(mapping *yaml.Node, key string) bool {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return false
	}
	out := make([]*yaml.Node, 0, len(mapping.Content))
	removed := false
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			removed = true
			continue
		}
		out = append(out, mapping.Content[i], mapping.Content[i+1])
	}
	if removed {
		mapping.Content = out
	}
	return removed
}

func appendMap(mapping *yaml.Node, key string, value *yaml.Node) {
	mapping.Content = append(mapping.Content, scalar(key), value)
}

func scalar(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}
