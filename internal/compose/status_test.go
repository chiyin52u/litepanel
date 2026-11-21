package compose

import "testing"

func TestParsePsJSONArray(t *testing.T) {
	raw := `[{"Name":"demo-app-1","Service":"app","State":"running","Health":"healthy","Status":"Up (healthy)","Image":"nginx"},{"Name":"demo-db-1","Service":"db","State":"exited","Health":"","Status":"Exited","Image":"postgres"}]`
	services, sum := parsePsJSON(raw)
	if len(services) != 2 || sum.Total != 2 || sum.Running != 1 || sum.Stopped != 1 || sum.Healthy != 1 {
		t.Fatalf("services=%v sum=%+v", services, sum)
	}
}

func TestParsePsNDJSON(t *testing.T) {
	raw := `{"Name":"a","Service":"web","State":"running","Health":"unhealthy"}
{"Name":"b","Service":"api","State":"running","Health":""}`
	services, sum := parsePsJSON(raw)
	if len(services) != 2 || sum.Running != 2 || sum.Unhealthy != 1 {
		t.Fatalf("services=%v sum=%+v", services, sum)
	}
}

func TestValidService(t *testing.T) {
	if !validService("web_api") || !validService("App.1") || validService("-bad") || validService("") {
		t.Fatal("validService")
	}
}

func TestMergeServiceNames(t *testing.T) {
	rows := []ServiceStatus{{Service: "app", State: "running", Health: "healthy"}}
	out, sum := mergeServiceNames(rows, []string{"app", "db"})
	if len(out) != 2 || out[1].State != "missing" || sum.Total != 2 || sum.Running != 1 || sum.Stopped != 1 {
		t.Fatalf("out=%v sum=%+v", out, sum)
	}
}
