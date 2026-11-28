package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---- storage (pvc, pv, storageclass) ----

type storageObj struct {
	Kind     string `json:"kind"`
	Metadata struct {
		meta
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Spec struct {
		// PVC
		VolumeName       string   `json:"volumeName"`
		StorageClassName string   `json:"storageClassName"`
		AccessModes      []string `json:"accessModes"`
		Resources        struct {
			Requests map[string]string `json:"requests"`
		} `json:"resources"`
		// PV
		Capacity                      map[string]string `json:"capacity"`
		PersistentVolumeReclaimPolicy string            `json:"persistentVolumeReclaimPolicy"`
		ClaimRef                      *struct {
			Namespace string `json:"namespace"`
			Name      string `json:"name"`
		} `json:"claimRef"`
	} `json:"spec"`
	Status struct {
		Phase    string            `json:"phase"`
		Capacity map[string]string `json:"capacity"`
	} `json:"status"`
	// StorageClass
	Provisioner          string `json:"provisioner"`
	ReclaimPolicy        string `json:"reclaimPolicy"`
	VolumeBindingMode    string `json:"volumeBindingMode"`
	AllowVolumeExpansion bool   `json:"allowVolumeExpansion"`
}

var shortModes = map[string]string{"ReadWriteOnce": "RWO", "ReadOnlyMany": "ROX", "ReadWriteMany": "RWX", "ReadWriteOncePod": "RWOP"}

func modes(m []string) string {
	out := make([]string, len(m))
	for i, x := range m {
		out[i] = shortModes[x]
		if out[i] == "" {
			out[i] = x
		}
	}
	return strings.Join(out, ",")
}

// Storage lista PVCs, PVs e StorageClasses. Com um namespace escolhido, só os
// PVCs dele e os PVs presos a eles (as classes valem pro cluster todo).
func Storage(ctx context.Context, kctx, ns string) (Table, error) {
	items, err := getList(ctx, kctx, "", "persistentvolumeclaims,persistentvolumes,storageclasses")
	if err != nil {
		return Table{}, err
	}
	return parseStorage(items, ns, time.Now())
}

var storageOrder = map[string]int{"pvc": 0, "pv": 1, "storageclass": 2}

func parseStorage(items []json.RawMessage, ns string, now time.Time) (Table, error) {
	t := Table{Columns: []string{"TIPO", "NAMESPACE", "NOME", "STATUS", "TAMANHO", "CLASSE", "DETALHE", "IDADE"}, StatusCol: 3}
	for _, raw := range items {
		var o storageObj
		if err := json.Unmarshal(raw, &o); err != nil {
			return t, err
		}
		md := o.Metadata
		age := Age(md.CreationTimestamp, now)
		r := Row{Namespace: md.Namespace, Name: md.Name}
		switch o.Kind {
		case "PersistentVolumeClaim":
			if ns != "" && md.Namespace != ns {
				continue
			}
			r.Kind = "persistentvolumeclaim"
			size := o.Status.Capacity["storage"]
			if size == "" {
				size = o.Spec.Resources.Requests["storage"]
			}
			detail := modes(o.Spec.AccessModes)
			if o.Spec.VolumeName != "" {
				detail += " · volume " + o.Spec.VolumeName
			}
			switch o.Status.Phase {
			case "Bound":
				r.Level = LevelOK
			case "Pending":
				r.Level, r.Note = LevelWarn, "o PVC ainda não ganhou um volume: veja os Events (classe com WaitForFirstConsumer espera um pod usar)"
			case "Lost":
				r.Level, r.Note = LevelErr, "o volume deste PVC sumiu"
			}
			r.Cells = []string{"pvc", md.Namespace, md.Name, o.Status.Phase, size, o.Spec.StorageClassName, detail, age}
		case "PersistentVolume":
			claim := ""
			if c := o.Spec.ClaimRef; c != nil {
				claim = c.Namespace + "/" + c.Name
				if ns != "" && c.Namespace != ns {
					continue
				}
			} else if ns != "" {
				continue
			}
			r.Kind, r.Namespace = "persistentvolume", ""
			detail := modes(o.Spec.AccessModes) + " · " + o.Spec.PersistentVolumeReclaimPolicy
			if claim != "" {
				detail += " · usado por " + claim
			}
			switch o.Status.Phase {
			case "Bound":
				r.Level = LevelOK
			case "Released":
				r.Level, r.Note = LevelWarn, "o PVC foi apagado mas o volume ficou (Retain): os dados continuam lá"
			case "Failed":
				r.Level, r.Note = LevelErr, "o volume falhou"
			}
			r.Cells = []string{"pv", "", md.Name, o.Status.Phase, o.Spec.Capacity["storage"], o.Spec.StorageClassName, detail, age}
		case "StorageClass":
			r.Kind, r.Namespace = "storageclass", ""
			status := ""
			if md.Annotations["storageclass.kubernetes.io/is-default-class"] == "true" {
				status = "padrão"
			}
			detail := o.Provisioner + " · " + o.ReclaimPolicy + " · " + o.VolumeBindingMode
			if o.AllowVolumeExpansion {
				detail += " · expande"
			}
			r.Cells = []string{"storageclass", "", md.Name, status, "-", "-", detail, age}
		default:
			continue
		}
		t.Rows = append(t.Rows, r)
	}
	sort.SliceStable(t.Rows, func(i, j int) bool {
		a, b := t.Rows[i], t.Rows[j]
		if a.Cells[0] != b.Cells[0] {
			return storageOrder[a.Cells[0]] < storageOrder[b.Cells[0]]
		}
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		return a.Name < b.Name
	})
	return t, nil
}

// ---- nodes ----

// Quantity lê uma quantidade do kubernetes (100m, 1.5, 512Mi, 2G…) como número
// (cores pra CPU, bytes pra memória).
func Quantity(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	mult := map[string]float64{
		"Ki": 1 << 10, "Mi": 1 << 20, "Gi": 1 << 30, "Ti": 1 << 40, "Pi": 1 << 50, "Ei": 1 << 60,
		"n": 1e-9, "u": 1e-6, "m": 1e-3, "k": 1e3, "M": 1e6, "G": 1e9, "T": 1e12, "P": 1e15, "E": 1e18,
	}
	for _, suf := range []string{"Ki", "Mi", "Gi", "Ti", "Pi", "Ei", "n", "u", "m", "k", "M", "G", "T", "P", "E"} {
		if strings.HasSuffix(s, suf) {
			v, err := strconv.ParseFloat(strings.TrimSuffix(s, suf), 64)
			if err != nil {
				return 0
			}
			return v * mult[suf]
		}
	}
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func fmtCPU(c float64) string {
	if c < 1 {
		return fmt.Sprintf("%.0fm", c*1000)
	}
	return strconv.FormatFloat(math.Round(c*10)/10, 'f', -1, 64)
}

func fmtMem(b float64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1fGi", b/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.0fMi", b/(1<<20))
	}
	return fmt.Sprintf("%.0fKi", b/(1<<10))
}

// share é "porcentagem · detalhe": a porcentagem na frente, que é o que
// sobra quando a coluna é cortada.
func share(a, b float64, detail string) string {
	if b <= 0 {
		return detail
	}
	return fmt.Sprintf("%.0f%% · %s", a/b*100, detail)
}

type nodeObj struct {
	Kind     string `json:"kind"`
	Metadata meta   `json:"metadata"`
	Spec     struct {
		Unschedulable bool `json:"unschedulable"`
		// pod
		NodeName   string `json:"nodeName"`
		Containers []struct {
			Resources struct {
				Requests map[string]string `json:"requests"`
			} `json:"resources"`
		} `json:"containers"`
	} `json:"spec"`
	Status struct {
		Phase       string            `json:"phase"` // pod
		Allocatable map[string]string `json:"allocatable"`
		Conditions  []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"conditions"`
		Addresses []struct {
			Type    string `json:"type"`
			Address string `json:"address"`
		} `json:"addresses"`
		NodeInfo struct {
			KubeletVersion string `json:"kubeletVersion"`
			OSImage        string `json:"osImage"`
		} `json:"nodeInfo"`
	} `json:"status"`
}

// usage é o uso real de um nó (kubectl top, precisa do metrics-server).
type usage struct{ cpu, mem float64 }

// Nodes lista os nós com o que está reservado (requests dos pods) e, se o
// cluster tiver metrics-server, o uso de verdade.
func Nodes(ctx context.Context, kctx, _ string) (Table, error) {
	items, err := getList(ctx, kctx, "", "nodes,pods")
	if err != nil {
		return Table{}, err
	}
	top := map[string]usage{}
	if out, err := run(ctx, append(base(kctx), "top", "nodes", "--no-headers")...); err == nil {
		for _, l := range strings.Split(string(out), "\n") {
			f := strings.Fields(l)
			if len(f) >= 4 {
				top[f[0]] = usage{Quantity(f[1]), Quantity(f[3])}
			}
		}
	}
	return parseNodes(items, top, time.Now())
}

func parseNodes(items []json.RawMessage, top map[string]usage, now time.Time) (Table, error) {
	// RES = reservado pelos pods (requests); USO = o que está gastando agora
	cols := []string{"NOME", "STATUS", "PAPÉIS", "VERSÃO", "IP", "CPU RES", "MEM RES", "PODS"}
	if len(top) > 0 {
		cols = append(cols, "CPU USO", "MEM USO")
	}
	t := Table{Columns: append(cols, "IDADE"), StatusCol: 1}
	type req struct {
		cpu, mem float64
		pods     int
	}
	reqs := map[string]*req{}
	var nodes []nodeObj
	for _, raw := range items {
		var o nodeObj
		if err := json.Unmarshal(raw, &o); err != nil {
			return t, err
		}
		switch o.Kind {
		case "Node":
			nodes = append(nodes, o)
		case "Pod":
			if o.Spec.NodeName == "" || o.Status.Phase == "Succeeded" || o.Status.Phase == "Failed" {
				continue
			}
			r := reqs[o.Spec.NodeName]
			if r == nil {
				r = &req{}
				reqs[o.Spec.NodeName] = r
			}
			r.pods++
			for _, c := range o.Spec.Containers {
				r.cpu += Quantity(c.Resources.Requests["cpu"])
				r.mem += Quantity(c.Resources.Requests["memory"])
			}
		}
	}
	for _, n := range nodes {
		md := n.Metadata
		row := Row{Kind: "node", Name: md.Name, Level: LevelOK}
		status := "NotReady"
		var pressure []string
		for _, c := range n.Status.Conditions {
			switch {
			case c.Type == "Ready" && c.Status == "True":
				status = "Ready"
			case strings.HasSuffix(c.Type, "Pressure") && c.Status == "True":
				pressure = append(pressure, c.Type)
			}
		}
		switch {
		case status != "Ready":
			row.Level, row.Note = LevelErr, "o nó não está pronto: os pods dele não rodam"
		case len(pressure) > 0:
			status += ", " + strings.Join(pressure, ",")
			row.Level, row.Note = LevelWarn, "o nó está sem folga ("+strings.Join(pressure, ", ")+")"
		}
		if n.Spec.Unschedulable {
			status += ", SchedulingDisabled"
			if row.Level < LevelWarn {
				row.Level, row.Note = LevelWarn, "nó isolado (cordon): não recebe pods novos"
			}
		}
		var roles []string
		for k := range md.Labels {
			if r, ok := strings.CutPrefix(k, "node-role.kubernetes.io/"); ok && r != "" {
				roles = append(roles, r)
			}
		}
		sort.Strings(roles)
		roleTxt := strings.Join(roles, ",")
		if roleTxt == "" {
			roleTxt = "-"
		}
		ip := ""
		for _, a := range n.Status.Addresses {
			if a.Type == "InternalIP" {
				ip = a.Address
			}
		}
		allocCPU, allocMem := Quantity(n.Status.Allocatable["cpu"]), Quantity(n.Status.Allocatable["memory"])
		r := reqs[md.Name]
		if r == nil {
			r = &req{}
		}
		cells := []string{md.Name, status, roleTxt, n.Status.NodeInfo.KubeletVersion, ip,
			share(r.cpu, allocCPU, fmtCPU(r.cpu)+"/"+fmtCPU(allocCPU)),
			share(r.mem, allocMem, fmtMem(r.mem)+"/"+fmtMem(allocMem)),
			fmt.Sprintf("%d/%s", r.pods, n.Status.Allocatable["pods"])}
		if len(top) > 0 {
			u, ok := top[md.Name]
			if ok {
				cells = append(cells, share(u.cpu, allocCPU, fmtCPU(u.cpu)), share(u.mem, allocMem, fmtMem(u.mem)))
				if allocMem > 0 && u.mem/allocMem > 0.9 && row.Level < LevelWarn {
					row.Level, row.Note = LevelWarn, "memória do nó acima de 90%"
				}
			} else {
				cells = append(cells, "?", "?")
			}
		}
		row.Cells = append(cells, Age(md.CreationTimestamp, now))
		t.Rows = append(t.Rows, row)
	}
	sort.SliceStable(t.Rows, func(i, j int) bool { return t.Rows[i].Name < t.Rows[j].Name })
	return t, nil
}

// ---- rbac ----

type rbacObj struct {
	Kind     string `json:"kind"`
	Metadata meta   `json:"metadata"`
	RoleRef  struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"roleRef"`
	Subjects []struct {
		Kind      string `json:"kind"`
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"subjects"`
}

// RBAC lista quem tem qual papel: uma linha por sujeito de cada binding.
// Com um namespace escolhido: os bindings dele e os de cluster que dão papel
// a contas desse namespace. Os do próprio kubernetes (system:) vêm marcados.
func RBAC(ctx context.Context, kctx, ns string) (Table, error) {
	items, err := getList(ctx, kctx, "", "rolebindings,clusterrolebindings,roles,clusterroles")
	if err != nil {
		return Table{}, err
	}
	return parseRBAC(items, ns, time.Now())
}

func parseRBAC(items []json.RawMessage, ns string, now time.Time) (Table, error) {
	t := Table{Columns: []string{"BINDING", "NAMESPACE", "NOME", "SUJEITO", "PAPEL", "IDADE"}, StatusCol: 4}
	roles := map[string]bool{} // "Role/ns/nome" e "ClusterRole//nome"
	var bindings []rbacObj
	for _, raw := range items {
		var o rbacObj
		if err := json.Unmarshal(raw, &o); err != nil {
			return t, err
		}
		switch o.Kind {
		case "Role", "ClusterRole":
			roles[o.Kind+"/"+o.Metadata.Namespace+"/"+o.Metadata.Name] = true
		case "RoleBinding", "ClusterRoleBinding":
			bindings = append(bindings, o)
		}
	}
	for _, b := range bindings {
		md := b.Metadata
		cluster := b.Kind == "ClusterRoleBinding"
		roleKey := b.RoleRef.Kind + "/" + md.Namespace + "/" + b.RoleRef.Name
		if b.RoleRef.Kind == "ClusterRole" {
			roleKey = "ClusterRole//" + b.RoleRef.Name
		}
		for _, s := range b.Subjects {
			sns := s.Namespace
			if s.Kind == "ServiceAccount" && sns == "" {
				sns = md.Namespace
			}
			if ns != "" && md.Namespace != ns && !(cluster && sns == ns) {
				continue
			}
			r := Row{Namespace: md.Namespace, Name: md.Name, Level: LevelOK,
				System: strings.HasPrefix(md.Name, "system:") || strings.HasPrefix(s.Name, "system:")}
			r.Kind = "rolebinding"
			kindTxt := "rolebinding"
			if cluster {
				r.Kind, kindTxt = "clusterrolebinding", "cluster"
			}
			var subj string
			switch s.Kind {
			case "ServiceAccount":
				subj = "sa " + sns + "/" + s.Name
				r.Subject = "system:serviceaccount:" + sns + ":" + s.Name
				r.SubjectNS = sns
			case "User":
				subj = "user " + s.Name
				r.Subject = s.Name
			case "Group":
				subj = "group " + s.Name
				r.Subject, r.SubjectGroup = s.Name, true
			default:
				subj = strings.ToLower(s.Kind) + " " + s.Name
			}
			role := "role " + b.RoleRef.Name
			if b.RoleRef.Kind == "ClusterRole" {
				role = "clusterrole " + b.RoleRef.Name
			}
			switch {
			case !roles[roleKey]:
				r.Level, r.Note = LevelErr, "o papel "+b.RoleRef.Name+" não existe: esse binding não dá permissão nenhuma"
				role += " (não existe)"
			case b.RoleRef.Name == "cluster-admin" && cluster && !r.System:
				r.Level, r.Note = LevelWarn, "acesso total ao cluster inteiro"
			}
			r.Cells = []string{kindTxt, md.Namespace, md.Name, subj, role, Age(md.CreationTimestamp, now)}
			t.Rows = append(t.Rows, r)
		}
	}
	sort.SliceStable(t.Rows, func(i, j int) bool {
		a, b := t.Rows[i], t.Rows[j]
		if a.System != b.System {
			return !a.System
		}
		if a.Cells[0] != b.Cells[0] {
			return a.Cells[0] == "cluster"
		}
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		return a.Name < b.Name
	})
	return t, nil
}

// CanI diz o que um sujeito pode fazer (kubectl auth can-i --list, se passando
// por ele). Pra ServiceAccount, no namespace dela.
func CanI(ctx context.Context, kctx, ns, subject string, group bool) (string, error) {
	args := append(base(kctx), "auth", "can-i", "--list")
	if group {
		args = append(args, "--as=mtsh-verificacao", "--as-group="+subject)
	} else {
		args = append(args, "--as="+subject)
	}
	if ns != "" {
		args = append(args, "-n", ns)
	}
	out, err := run(ctx, args...)
	return string(out), err
}

// ---- ações (mudam o cluster: a tela confirma antes) ----

// Restart reinicia um deployment (kubectl rollout restart): os pods são
// trocados um a um, sem derrubar tudo de uma vez.
func Restart(ctx context.Context, kctx, ns, kind, name string) (string, error) {
	out, err := run(ctx, append(base(kctx), "-n", ns, "rollout", "restart", kind+"/"+name)...)
	return strings.TrimSpace(string(out)), err
}

// Scale muda o número de réplicas.
func Scale(ctx context.Context, kctx, ns, kind, name string, replicas int) (string, error) {
	out, err := run(ctx, append(base(kctx), "-n", ns, "scale", kind+"/"+name, "--replicas="+strconv.Itoa(replicas))...)
	return strings.TrimSpace(string(out)), err
}
