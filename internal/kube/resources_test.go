package kube

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)

func items(t *testing.T, s string) []json.RawMessage {
	t.Helper()
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal([]byte(s), &list); err != nil {
		t.Fatal(err)
	}
	return list.Items
}

func cells(r Row) string { return strings.Join(r.Cells, " | ") }

func TestParseWorkloads(t *testing.T) {
	tb, err := parseWorkloads(items(t, `{"items": [
	  {"kind": "Job", "metadata": {"name": "migra", "namespace": "app", "creationTimestamp": "2026-01-10T11:00:00Z"},
	   "spec": {"completions": 1, "template": {"spec": {"containers": [{"image": "migra:1"}]}}},
	   "status": {"failed": 3, "active": 0}},
	  {"kind": "Deployment", "metadata": {"name": "web", "namespace": "app", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "spec": {"replicas": 3, "selector": {"matchLabels": {"app": "web", "tier": "front"}},
	            "template": {"spec": {"containers": [{"image": "nginx:1.27"}]}}},
	   "status": {"replicas": 3, "readyReplicas": 2, "updatedReplicas": 3}},
	  {"kind": "Deployment", "metadata": {"name": "api", "namespace": "app", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "spec": {"replicas": 2, "template": {"spec": {"containers": [{"image": "api:2"}]}}},
	   "status": {"readyReplicas": 0}},
	  {"kind": "CronJob", "metadata": {"name": "backup", "namespace": "app", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "spec": {"schedule": "0 3 * * *", "jobTemplate": {"spec": {"template": {"spec": {"containers": [{"image": "bkp:1"}]}}}}},
	   "status": {"lastScheduleTime": "2026-01-10T03:00:00Z", "active": []}},
	  {"kind": "DaemonSet", "metadata": {"name": "agent", "namespace": "kube", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "spec": {"template": {"spec": {"containers": [{"image": "agent:1"}]}}},
	   "status": {"numberReady": 2, "desiredNumberScheduled": 2}}
	]}`), now)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		row   string
		level Level
		sel   string
	}{
		{"deploy | app | api | 0/2 | nenhuma réplica pronta | api:2 | 9d", LevelErr, ""},
		{"deploy | app | web | 2/3 | subindo | nginx:1.27 | 9d", LevelWarn, "app=web,tier=front"},
		{"cronjob | app | backup | 0 3 * * * | última há 9h | bkp:1 | 9d", LevelOK, ""},
		{"job | app | migra | 0/1 | falhou (3) | migra:1 | 1h", LevelErr, ""},
		{"ds | kube | agent | 2/2 | ok | agent:1 | 9d", LevelOK, ""},
	}
	if len(tb.Rows) != len(want) {
		t.Fatalf("%d linhas", len(tb.Rows))
	}
	for i, w := range want {
		r := tb.Rows[i]
		if cells(r) != w.row || r.Level != w.level || r.Selector != w.sel {
			t.Errorf("linha %d = %q (nível %d, seletor %q)\n quero %q (nível %d, seletor %q)", i, cells(r), r.Level, r.Selector, w.row, w.level, w.sel)
		}
	}
}

func TestParseServices(t *testing.T) {
	tb, err := parseServices(items(t, `{"items": [
	  {"kind": "Service", "metadata": {"name": "web", "namespace": "app", "creationTimestamp": "2026-01-09T12:00:00Z"},
	   "spec": {"type": "ClusterIP", "clusterIP": "10.43.0.10", "selector": {"app": "web"},
	            "ports": [{"port": 80, "targetPort": 8080, "protocol": "TCP"}, {"name": "dns", "port": 53, "targetPort": 53, "protocol": "UDP"}]}},
	  {"kind": "Service", "metadata": {"name": "fantasma", "namespace": "app", "creationTimestamp": "2026-01-09T12:00:00Z"},
	   "spec": {"type": "NodePort", "clusterIP": "10.43.0.11", "selector": {"app": "sumiu"},
	            "ports": [{"port": 443, "targetPort": "https", "nodePort": 30443}]}},
	  {"kind": "Service", "metadata": {"name": "lb", "namespace": "app", "creationTimestamp": "2026-01-09T12:00:00Z"},
	   "spec": {"type": "LoadBalancer", "clusterIP": "10.43.0.12", "selector": {"app": "web"}, "ports": [{"port": 80, "targetPort": 80}]},
	   "status": {"loadBalancer": {"ingress": [{"ip": "203.0.113.5"}]}}},
	  {"kind": "EndpointSlice", "metadata": {"name": "web-abc", "namespace": "app", "labels": {"kubernetes.io/service-name": "web"}},
	   "endpoints": [{"conditions": {"ready": true}}, {"conditions": {"ready": false}}]},
	  {"kind": "EndpointSlice", "metadata": {"name": "lb-abc", "namespace": "app", "labels": {"kubernetes.io/service-name": "lb"}},
	   "endpoints": [{"conditions": {"ready": true}}]}
	]}`), now)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		row   string
		level Level
	}{
		{"app | fantasma | NodePort | 10.43.0.11 | - | 443→https:30443 | nenhum | 24h", LevelErr},
		{"app | lb | LoadBalancer | 10.43.0.12 | 203.0.113.5 | 80 | 1/1 | 24h", LevelOK},
		{"app | web | ClusterIP | 10.43.0.10 | - | 80→8080,53/UDP | 1/2 | 24h", LevelWarn},
	}
	for i, w := range want {
		if r := tb.Rows[i]; cells(r) != w.row || r.Level != w.level {
			t.Errorf("linha %d = %q (nível %d), quero %q (nível %d)", i, cells(r), r.Level, w.row, w.level)
		}
	}
}

func TestParseIngresses(t *testing.T) {
	tb, err := parseIngresses(items(t, `{"items": [
	  {"kind": "Service", "metadata": {"name": "web", "namespace": "app"}, "spec": {"ports": [{"name": "http", "port": 80}]}},
	  {"kind": "Ingress", "metadata": {"name": "site", "namespace": "app", "creationTimestamp": "2026-01-09T12:00:00Z"},
	   "spec": {"tls": [{"hosts": ["a.example.com"]}], "rules": [
	     {"host": "a.example.com", "http": {"paths": [
	       {"path": "/", "backend": {"service": {"name": "web", "port": {"number": 80}}}},
	       {"path": "/api", "backend": {"service": {"name": "api", "port": {"number": 8080}}}}]}},
	     {"host": "b.example.com", "http": {"paths": [{"path": "/", "backend": {"service": {"name": "web", "port": {"number": 81}}}}]}}]}},
	  {"kind": "IngressRoute", "metadata": {"name": "storage", "namespace": "app", "creationTimestamp": "2026-01-09T12:00:00Z"},
	   "spec": {"tls": {"secretName": "x"}, "routes": [
	     {"match": "Host(`+"`s3.example.com`"+`) && PathPrefix(`+"`/`"+`)", "services": [{"name": "minio", "port": 9000}]},
	     {"match": "Host(`+"`w.example.com`"+`)", "services": [{"name": "web", "port": "http"}, {"name": "mw", "kind": "TraefikService"}]}]}}
	]}`), now)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		row   string
		level Level
	}{
		{"ingress | app | site | a.example.com (tls) | / | web:80 | 24h", LevelOK},
		{"ingress | app | site | a.example.com (tls) | /api | api:8080 (não existe) | 24h", LevelErr},
		{"ingress | app | site | b.example.com | / | web:81 (porta não existe) | 24h", LevelErr},
		{"route | app | storage | s3.example.com (tls) | / | minio:9000 (não existe) | 24h", LevelErr},
		{"route | app | storage | w.example.com (tls) | / | web:http | 24h", LevelOK},
		{"route | app | storage | w.example.com (tls) | / | mw | 24h", LevelNone},
	}
	if len(tb.Rows) != len(want) {
		t.Fatalf("%d linhas: %v", len(tb.Rows), tb.Rows)
	}
	for i, w := range want {
		if r := tb.Rows[i]; cells(r) != w.row || r.Level != w.level {
			t.Errorf("linha %d = %q (nível %d), quero %q (nível %d)", i, cells(r), r.Level, w.row, w.level)
		}
	}
}

func TestParseEvents(t *testing.T) {
	tb, err := parseEvents(items(t, `{"items": [
	  {"metadata": {"namespace": "app"}, "type": "Normal", "reason": "Pulled", "message": "ok",
	   "count": 1, "lastTimestamp": "2026-01-10T11:59:00Z", "involvedObject": {"kind": "Pod", "name": "web-1", "namespace": "app"}},
	  {"metadata": {"namespace": "app"}, "type": "Warning", "reason": "BackOff", "message": "Back-off\n restarting",
	   "count": 7, "lastTimestamp": "2026-01-10T11:00:00Z", "involvedObject": {"kind": "Pod", "name": "api-1", "namespace": "app"}},
	  {"metadata": {"namespace": "app", "creationTimestamp": "2026-01-10T11:58:00Z"}, "type": "Normal", "reason": "Scheduled", "message": "x",
	   "eventTime": "2026-01-10T11:58:30Z", "involvedObject": {"kind": "Pod", "name": "web-2", "namespace": "app"}}
	]}`), now)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"1h | Warning | app | pod/api-1 | BackOff | 7 | Back-off restarting", // aviso primeiro
		"1m | Normal | app | pod/web-1 | Pulled | 1 | ok",
		"1m | Normal | app | pod/web-2 | Scheduled | 1 | x",
	}
	for i, w := range want {
		if got := cells(tb.Rows[i]); got != w {
			t.Errorf("linha %d = %q, quero %q", i, got, w)
		}
	}
	if tb.Rows[0].Level != LevelWarn || tb.Rows[0].Kind != "pod" || tb.Rows[0].Name != "api-1" {
		t.Errorf("aviso: %+v", tb.Rows[0])
	}
}

func TestMatchParts(t *testing.T) {
	h, p := matchParts("Host(`a.com`, `b.com`) && (PathPrefix(`/api`) || Path(`/x`))")
	if h != "a.com,b.com" || p != "/api,/x" {
		t.Fatalf("hosts %q caminhos %q", h, p)
	}
}

func TestParseConfig(t *testing.T) {
	tb, err := parseConfig(items(t, `{"items": [
	  {"kind": "Secret", "metadata": {"name": "db", "namespace": "app", "creationTimestamp": "2026-01-09T12:00:00Z"},
	   "type": "Opaque", "data": {"senha": "czNuaGE=", "usuario": "YWRtaW4="}},
	  {"kind": "ConfigMap", "metadata": {"name": "web-conf", "namespace": "app", "creationTimestamp": "2026-01-09T12:00:00Z"},
	   "data": {"nginx.conf": "server {}"}},
	  {"kind": "Secret", "metadata": {"name": "cert", "namespace": "app", "creationTimestamp": "2026-01-09T12:00:00Z"},
	   "type": "kubernetes.io/tls", "data": {"tls.crt": "x", "tls.key": "y"}}
	]}`), now)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"configmap | app | web-conf | - | 1: nginx.conf | 24h",
		"secret | app | cert | tls | 2: tls.crt, tls.key | 24h",
		"secret | app | db | Opaque | 2: senha, usuario | 24h",
	}
	for i, w := range want {
		if got := cells(tb.Rows[i]); got != w {
			t.Errorf("linha %d = %q, quero %q", i, got, w)
		}
	}
	for _, r := range tb.Rows {
		for _, c := range r.Cells {
			if strings.Contains(c, "czNuaGE") || strings.Contains(c, "YWRtaW4") {
				t.Fatal("valor de secret apareceu na tabela")
			}
		}
	}
}

func TestMaskSecretYAML(t *testing.T) {
	y := `apiVersion: v1
data:
  senha: czNuaGE=
  chave.pem: |
    -----BEGIN-----
    abc
  usuario: YWRtaW4=
kind: Secret
metadata:
  annotations:
    kubectl.kubernetes.io/last-applied-configuration: |
      {"data":{"senha":"czNuaGE="}}
    outra: valor
  name: db
type: Opaque`
	got := MaskSecretYAML(y)
	for _, leak := range []string{"czNuaGE", "YWRtaW4", "BEGIN", "abc"} {
		if strings.Contains(got, leak) {
			t.Fatalf("vazou %q:\n%s", leak, got)
		}
	}
	for _, keep := range []string{"  senha: •••", "  chave.pem: •••", "  usuario: •••", "    outra: valor", "  name: db", "type: Opaque", "kind: Secret"} {
		if !strings.Contains(got, keep) {
			t.Fatalf("sumiu %q:\n%s", keep, got)
		}
	}
}

func TestDropFirstCol(t *testing.T) {
	tb, _ := parseWorkloads(items(t, `{"items": [
	  {"kind": "Deployment", "metadata": {"name": "web", "namespace": "app", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "spec": {"replicas": 1, "template": {"spec": {"containers": [{"image": "nginx"}]}}}, "status": {"readyReplicas": 1, "updatedReplicas": 1}}
	]}`), now)
	d := dropFirstCol(tb)
	if d.Columns[0] != "NAMESPACE" || d.Columns[d.StatusCol] != "STATUS" || cells(d.Rows[0]) != "app | web | 1/1 | ok | nginx | 9d" {
		t.Fatalf("%v %d %q", d.Columns, d.StatusCol, cells(d.Rows[0]))
	}
}
