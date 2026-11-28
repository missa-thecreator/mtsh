package kube

import (
	"strings"
	"testing"
)

func TestQuantity(t *testing.T) {
	for in, want := range map[string]float64{
		"100m": 0.1, "2": 2, "1.5": 1.5, "512Mi": 512 << 20, "1Gi": 1 << 30, "1k": 1000, "250M": 250e6, "": 0, "lixo": 0,
	} {
		if got := Quantity(in); got != want {
			t.Errorf("Quantity(%q) = %v, quero %v", in, got, want)
		}
	}
}

func TestParseStorage(t *testing.T) {
	data := `{"items": [
	  {"kind": "StorageClass", "metadata": {"name": "local", "creationTimestamp": "2026-01-01T12:00:00Z",
	   "annotations": {"storageclass.kubernetes.io/is-default-class": "true"}},
	   "provisioner": "rancher.io/local-path", "reclaimPolicy": "Delete", "volumeBindingMode": "WaitForFirstConsumer"},
	  {"kind": "PersistentVolume", "metadata": {"name": "pv-1", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "spec": {"capacity": {"storage": "5Gi"}, "accessModes": ["ReadWriteOnce"], "persistentVolumeReclaimPolicy": "Retain",
	            "storageClassName": "nfs", "claimRef": {"namespace": "app", "name": "dados"}}, "status": {"phase": "Bound"}},
	  {"kind": "PersistentVolume", "metadata": {"name": "pv-velho", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "spec": {"capacity": {"storage": "1Gi"}, "persistentVolumeReclaimPolicy": "Retain",
	            "claimRef": {"namespace": "outro", "name": "x"}}, "status": {"phase": "Released"}},
	  {"kind": "PersistentVolumeClaim", "metadata": {"name": "dados", "namespace": "app", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "spec": {"volumeName": "pv-1", "storageClassName": "nfs", "accessModes": ["ReadWriteOnce"]},
	   "status": {"phase": "Bound", "capacity": {"storage": "5Gi"}}},
	  {"kind": "PersistentVolumeClaim", "metadata": {"name": "novo", "namespace": "app", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "spec": {"storageClassName": "local", "accessModes": ["ReadWriteOnce"], "resources": {"requests": {"storage": "1Gi"}}},
	   "status": {"phase": "Pending"}}
	]}`
	tb, err := parseStorage(items(t, data), "", now)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		row   string
		level Level
	}{
		{"pvc | app | dados | Bound | 5Gi | nfs | RWO · volume pv-1 | 9d", LevelOK},
		{"pvc | app | novo | Pending | 1Gi | local | RWO | 9d", LevelWarn},
		{"pv |  | pv-1 | Bound | 5Gi | nfs | RWO · Retain · usado por app/dados | 9d", LevelOK},
		{"pv |  | pv-velho | Released | 1Gi |  |  · Retain · usado por outro/x | 9d", LevelWarn},
		{"storageclass |  | local | padrão | - | - | rancher.io/local-path · Delete · WaitForFirstConsumer | 9d", LevelNone},
	}
	if len(tb.Rows) != len(want) {
		t.Fatalf("%d linhas", len(tb.Rows))
	}
	for i, w := range want {
		if r := tb.Rows[i]; cells(r) != w.row || r.Level != w.level {
			t.Errorf("linha %d = %q (nível %d), quero %q (nível %d)", i, cells(r), r.Level, w.row, w.level)
		}
	}
	// com namespace: só os PVCs dele, os PVs presos a eles e as classes
	tb, _ = parseStorage(items(t, data), "app", now)
	var names []string
	for _, r := range tb.Rows {
		names = append(names, r.Name)
	}
	if strings.Join(names, ",") != "dados,novo,pv-1,local" {
		t.Fatalf("filtrado: %v", names)
	}
}

func TestParseNodes(t *testing.T) {
	data := `{"items": [
	  {"kind": "Node", "metadata": {"name": "n1", "creationTimestamp": "2026-01-01T12:00:00Z",
	   "labels": {"node-role.kubernetes.io/control-plane": "true", "node-role.kubernetes.io/etcd": "true"}},
	   "status": {"allocatable": {"cpu": "4", "memory": "8Gi", "pods": "110"},
	     "conditions": [{"type": "Ready", "status": "True"}, {"type": "MemoryPressure", "status": "False"}],
	     "addresses": [{"type": "InternalIP", "address": "192.0.2.1"}], "nodeInfo": {"kubeletVersion": "v1.30.0"}}},
	  {"kind": "Node", "metadata": {"name": "n2", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "spec": {"unschedulable": true},
	   "status": {"allocatable": {"cpu": "2", "memory": "4Gi", "pods": "110"},
	     "conditions": [{"type": "Ready", "status": "False"}], "nodeInfo": {"kubeletVersion": "v1.30.0"}}},
	  {"kind": "Pod", "metadata": {"name": "a"}, "spec": {"nodeName": "n1", "containers": [
	     {"resources": {"requests": {"cpu": "500m", "memory": "1Gi"}}}, {"resources": {"requests": {"cpu": "500m"}}}]},
	   "status": {"phase": "Running"}},
	  {"kind": "Pod", "metadata": {"name": "feito"}, "spec": {"nodeName": "n1", "containers": [
	     {"resources": {"requests": {"cpu": "2"}}}]}, "status": {"phase": "Succeeded"}}
	]}`
	top := map[string]usage{"n1": {cpu: 0.2, mem: 2 << 30}}
	tb, err := parseNodes(items(t, data), top, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := cells(tb.Rows[0]); got != "n1 | Ready | control-plane,etcd | v1.30.0 | 192.0.2.1 | 25% · 1/4 | 12% · 1.0Gi/8.0Gi | 1/110 | 5% · 200m | 25% · 2.0Gi | 9d" {
		t.Errorf("n1 = %q", got)
	}
	if r := tb.Rows[1]; r.Level != LevelErr || !strings.Contains(r.Cells[1], "NotReady, SchedulingDisabled") || r.Cells[8] != "?" {
		t.Errorf("n2 = %q nível %d", cells(r), r.Level)
	}
}

func TestParseRBAC(t *testing.T) {
	data := `{"items": [
	  {"kind": "ClusterRole", "metadata": {"name": "cluster-admin"}},
	  {"kind": "Role", "metadata": {"name": "leitor", "namespace": "app"}},
	  {"kind": "ClusterRoleBinding", "metadata": {"name": "ci-admin", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "roleRef": {"kind": "ClusterRole", "name": "cluster-admin"},
	   "subjects": [{"kind": "ServiceAccount", "name": "ci", "namespace": "app"}, {"kind": "Group", "name": "devs"}]},
	  {"kind": "RoleBinding", "metadata": {"name": "leitores", "namespace": "app", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "roleRef": {"kind": "Role", "name": "leitor"}, "subjects": [{"kind": "User", "name": "ana"}, {"kind": "ServiceAccount", "name": "web"}]},
	  {"kind": "RoleBinding", "metadata": {"name": "quebrado", "namespace": "app", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "roleRef": {"kind": "Role", "name": "sumiu"}, "subjects": [{"kind": "User", "name": "bia"}]},
	  {"kind": "ClusterRoleBinding", "metadata": {"name": "system:node", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "roleRef": {"kind": "ClusterRole", "name": "cluster-admin"}, "subjects": [{"kind": "Group", "name": "system:nodes"}]},
	  {"kind": "RoleBinding", "metadata": {"name": "outro", "namespace": "x", "creationTimestamp": "2026-01-01T12:00:00Z"},
	   "roleRef": {"kind": "ClusterRole", "name": "cluster-admin"}, "subjects": [{"kind": "User", "name": "zé"}]}
	]}`
	tb, err := parseRBAC(items(t, data), "app", now)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		row   string
		level Level
	}{
		{"cluster |  | ci-admin | sa app/ci | clusterrole cluster-admin | 9d", LevelWarn}, // o grupo devs não é do namespace app
		{"rolebinding | app | leitores | user ana | role leitor | 9d", LevelOK},
		{"rolebinding | app | leitores | sa app/web | role leitor | 9d", LevelOK},
		{"rolebinding | app | quebrado | user bia | role sumiu (não existe) | 9d", LevelErr},
	}
	if len(tb.Rows) != len(want) {
		t.Fatalf("%d linhas: %v", len(tb.Rows), tb.Rows)
	}
	for i, w := range want {
		if r := tb.Rows[i]; cells(r) != w.row || r.Level != w.level {
			t.Errorf("linha %d = %q (nível %d), quero %q (nível %d)", i, cells(r), r.Level, w.row, w.level)
		}
	}
	if r := tb.Rows[2]; r.Subject != "system:serviceaccount:app:web" || r.SubjectNS != "app" {
		t.Errorf("sujeito da sa: %+v", r)
	}
	// todos os namespaces: o do sistema vem marcado e por último
	tb, _ = parseRBAC(items(t, data), "", now)
	if last := tb.Rows[len(tb.Rows)-1]; !last.System || last.Name != "system:node" {
		t.Errorf("último = %+v", last)
	}
}
