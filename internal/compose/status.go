package compose

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ServiceStatus is one row from `docker compose ps`.
type ServiceStatus struct {
	Service string `json:"service"`
	Name    string `json:"name,omitempty"`
	State   string `json:"state"`
	Health  string `json:"health,omitempty"`
	Status  string `json:"status,omitempty"`
	Image   string `json:"image,omitempty"`
}

// StatusSummary rolls up service states for list views.
type StatusSummary struct {
	Running   int `json:"running"`
	Stopped   int `json:"stopped"`
	Total     int `json:"total"`
	Healthy   int `json:"healthy,omitempty"`
	Unhealthy int `json:"unhealthy,omitempty"`
}

type psRow struct {
	Name    string `json:"Name"`
	Service string `json:"Service"`
	State   string `json:"State"`
	Health  string `json:"Health"`
	Status  string `json:"Status"`
	Image   string `json:"Image"`
}

func (m *Manager) Ps(ctx context.Context, name string) ([]ServiceStatus, StatusSummary, error) {
	dir, err := m.dir(name)
	if err != nil {
		return nil, StatusSummary{}, err
	}
	file := filepath.Join(dir, "docker-compose.yml")
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "docker", "compose", "-p", name, "-f", file, "ps", "-a", "--format", "json")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if _, finErr := finishCompose(cctx, text, err); finErr != nil {
			if looksLikeEmptyProject(text) {
				text = ""
			} else {
				return nil, StatusSummary{}, finErr
			}
		}
	}
	services, sum := parsePsJSON(text)
	if names, err := m.ServiceNames(ctx, name); err == nil {
		services, sum = mergeServiceNames(services, names)
	}
	return services, sum, nil
}

func mergeServiceNames(rows []ServiceStatus, names []string) ([]ServiceStatus, StatusSummary) {
	by := map[string]ServiceStatus{}
	for _, row := range rows {
		if row.Service == "" {
			continue
		}
		// Prefer the first row per service (compose may scale replicas).
		if _, ok := by[row.Service]; !ok {
			by[row.Service] = row
		}
	}
	out := make([]ServiceStatus, 0, len(names)+len(rows))
	seen := map[string]bool{}
	for _, name := range names {
		seen[name] = true
		if row, ok := by[name]; ok {
			out = append(out, row)
			continue
		}
		out = append(out, ServiceStatus{Service: name, State: "missing"})
	}
	for _, row := range rows {
		if row.Service == "" || seen[row.Service] {
			continue
		}
		seen[row.Service] = true
		out = append(out, row)
	}
	sum := StatusSummary{}
	counted := map[string]bool{}
	for _, row := range out {
		if counted[row.Service] {
			continue
		}
		counted[row.Service] = true
		sum.Total++
		if isRunningState(row.State) {
			sum.Running++
		} else {
			sum.Stopped++
		}
		switch row.Health {
		case "healthy":
			sum.Healthy++
		case "unhealthy":
			sum.Unhealthy++
		}
	}
	return out, sum
}

func (m *Manager) StatusForList(ctx context.Context, items []Project) []Project {
	if len(items) == 0 {
		return items
	}
	type result struct {
		i   int
		sum *StatusSummary
	}
	ch := make(chan result, len(items))
	for i := range items {
		go func(i int) {
			_, sum, err := m.Ps(ctx, items[i].Name)
			if err != nil {
				ch <- result{i: i}
				return
			}
			s := sum
			ch <- result{i: i, sum: &s}
		}(i)
	}
	for range items {
		r := <-ch
		if r.sum != nil {
			items[r.i].Status = r.sum
		}
	}
	return items
}

func parsePsJSON(text string) ([]ServiceStatus, StatusSummary) {
	text = strings.TrimSpace(text)
	if text == "" {
		return []ServiceStatus{}, StatusSummary{}
	}
	var rows []psRow
	if strings.HasPrefix(text, "[") {
		_ = json.Unmarshal([]byte(text), &rows)
	} else {
		dec := json.NewDecoder(bytes.NewReader([]byte(text)))
		for {
			var row psRow
			if err := dec.Decode(&row); err != nil {
				break
			}
			rows = append(rows, row)
		}
		if len(rows) == 0 {
			for _, line := range strings.Split(text, "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				var row psRow
				if json.Unmarshal([]byte(line), &row) == nil && row.Service != "" {
					rows = append(rows, row)
				}
			}
		}
	}
	out := make([]ServiceStatus, 0, len(rows))
	sum := StatusSummary{}
	seen := map[string]bool{}
	for _, row := range rows {
		svc := strings.TrimSpace(row.Service)
		if svc == "" {
			continue
		}
		state := strings.ToLower(strings.TrimSpace(row.State))
		health := strings.ToLower(strings.TrimSpace(row.Health))
		out = append(out, ServiceStatus{
			Service: svc,
			Name:    strings.TrimSpace(row.Name),
			State:   state,
			Health:  health,
			Status:  strings.TrimSpace(row.Status),
			Image:   strings.TrimSpace(row.Image),
		})
		if seen[svc] {
			continue
		}
		seen[svc] = true
		sum.Total++
		if isRunningState(state) {
			sum.Running++
		} else {
			sum.Stopped++
		}
		switch health {
		case "healthy":
			sum.Healthy++
		case "unhealthy":
			sum.Unhealthy++
		}
	}
	return out, sum
}

func isRunningState(state string) bool {
	switch state {
	case "running", "up":
		return true
	default:
		return false
	}
}

func looksLikeEmptyProject(text string) bool {
	low := strings.ToLower(text)
	return text == "" ||
		strings.Contains(low, "no containers") ||
		strings.Contains(low, "no such file") ||
		strings.Contains(low, "not found")
}
