package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Level é a gravidade de uma linha: pinta de verde, âmbar ou vermelho.
type Level int

const (
	LevelNone Level = iota // sem opinião (cor normal)
	LevelOK
	LevelWarn
	LevelErr
)

// Row é uma linha de uma tabela de recursos.
type Row struct {
	Kind      string // recurso pro kubectl (deployment, service…), pra describe/yaml
	Namespace string
	Name      string
	Cells     []string
	Level     Level
	Selector  string // seletor de pods (k=v,k2=v2), quando o recurso tem pods
	Note      string // explicação do Level (vai pro rodapé quando a linha está selecionada)

	System bool  // do próprio kubernetes (RBAC system:…): escondido por padrão
	Ports  []int // services: as portas (pro port-forward)

	// RBAC: quem recebe o papel, pra perguntar "o que pode fazer"
	Subject      string // usuário (ou system:serviceaccount:ns:nome) ou grupo
	SubjectNS    string // namespace da ServiceAccount
	SubjectGroup bool
}

// Table é o que a visualização desenha: colunas e linhas já em texto.
type Table struct {
	Columns   []string
	StatusCol int // coluna pintada conforme o Level (-1 = nenhuma)
	Rows      []Row
}

// item é o pedaço comum de qualquer objeto do kubernetes.
type meta struct {
	Name              string            `json:"name"`
	Namespace         string            `json:"namespace"`
	CreationTimestamp time.Time         `json:"creationTimestamp"`
	Labels            map[string]string `json:"labels"`
}

// getList roda kubectl get (um ou mais tipos) e devolve os itens crus.
func getList(ctx context.Context, kctx, ns, kinds string) ([]json.RawMessage, error) {
	args := append(base(kctx), "get", kinds, "-o", "json")
	if ns == "" {
		args = append(args, "--all-namespaces")
	} else {
		args = append(args, "-n", ns)
	}
	out, err := run(ctx, args...)
	if err != nil {
		return nil, err
	}
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("resposta inesperada do kubectl: %w", err)
	}
	return list.Items, nil
}

func selectorText(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + m[k]
	}
	return strings.Join(parts, ",")
}

func sortRows(rows []Row) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Namespace != rows[j].Namespace {
			return rows[i].Namespace < rows[j].Namespace
		}
		return rows[i].Name < rows[j].Name
	})
}

// ---- workloads ----

type workload struct {
	Kind     string `json:"kind"`
	Metadata meta   `json:"metadata"`
	Spec     struct {
		Replicas    *int `json:"replicas"`
		Completions *int `json:"completions"`
		Selector    struct {
			MatchLabels map[string]string `json:"matchLabels"`
		} `json:"selector"`
		Template    podTemplate `json:"template"`
		Schedule    string      `json:"schedule"`
		Suspend     *bool       `json:"suspend"`
		JobTemplate struct {
			Spec struct {
				Template podTemplate `json:"template"`
			} `json:"spec"`
		} `json:"jobTemplate"`
	} `json:"spec"`
	Status struct {
		Replicas               int             `json:"replicas"`
		ReadyReplicas          int             `json:"readyReplicas"`
		UpdatedReplicas        int             `json:"updatedReplicas"`
		NumberReady            int             `json:"numberReady"`
		DesiredNumberScheduled int             `json:"desiredNumberScheduled"`
		Succeeded              int             `json:"succeeded"`
		Failed                 int             `json:"failed"`
		Active                 json.RawMessage `json:"active"` // número no Job, lista no CronJob
		LastScheduleTime       *time.Time      `json:"lastScheduleTime"`
	} `json:"status"`
}

type podTemplate struct {
	Spec struct {
		Containers []struct {
			Image string `json:"image"`
		} `json:"containers"`
	} `json:"spec"`
}

func (t podTemplate) image() string {
	var imgs []string
	for _, c := range t.Spec.Containers {
		imgs = append(imgs, c.Image)
	}
	return strings.Join(imgs, ", ")
}

// Workloads lista deployments, statefulsets, daemonsets, jobs e cronjobs.
func Workloads(ctx context.Context, kctx, ns string) (Table, error) {
	items, err := getList(ctx, kctx, ns, "deployments,statefulsets,daemonsets,jobs,cronjobs")
	if err != nil {
		return Table{}, err
	}
	return parseWorkloads(items, time.Now())
}

var workloadOrder = map[string]int{"Deployment": 0, "StatefulSet": 1, "DaemonSet": 2, "CronJob": 3, "Job": 4}

func parseWorkloads(items []json.RawMessage, now time.Time) (Table, error) {
	t := Table{Columns: []string{"TIPO", "NAMESPACE", "NOME", "PRONTOS", "STATUS", "IMAGEM", "IDADE"}, StatusCol: 4}
	for _, raw := range items {
		var w workload
		if err := json.Unmarshal(raw, &w); err != nil {
			return t, err
		}
		r := Row{Namespace: w.Metadata.Namespace, Name: w.Metadata.Name, Selector: selectorText(w.Spec.Selector.MatchLabels)}
		var ready, status, kindLabel string
		img := w.Spec.Template.image()
		switch w.Kind {
		case "Deployment", "StatefulSet":
			r.Kind, kindLabel = strings.ToLower(w.Kind), map[string]string{"Deployment": "deploy", "StatefulSet": "sts"}[w.Kind]
			want := 1
			if w.Spec.Replicas != nil {
				want = *w.Spec.Replicas
			}
			ready = fmt.Sprintf("%d/%d", w.Status.ReadyReplicas, want)
			switch {
			case want == 0:
				status, r.Level = "parado (0 réplicas)", LevelNone
			case w.Status.ReadyReplicas == 0:
				status, r.Level, r.Note = "nenhuma réplica pronta", LevelErr, "nenhum pod pronto: veja os pods (enter) e os Events"
			case w.Status.ReadyReplicas < want:
				status, r.Level, r.Note = "subindo", LevelWarn, "nem todas as réplicas estão prontas"
			case w.Status.UpdatedReplicas < want && w.Kind == "Deployment":
				status, r.Level = "atualizando", LevelWarn
			default:
				status, r.Level = "ok", LevelOK
			}
		case "DaemonSet":
			r.Kind, kindLabel = "daemonset", "ds"
			ready = fmt.Sprintf("%d/%d", w.Status.NumberReady, w.Status.DesiredNumberScheduled)
			if w.Status.NumberReady < w.Status.DesiredNumberScheduled {
				status, r.Level = "subindo", LevelWarn
			} else {
				status, r.Level = "ok", LevelOK
			}
		case "Job":
			r.Kind, kindLabel = "job", "job"
			want := 1
			if w.Spec.Completions != nil {
				want = *w.Spec.Completions
			}
			var active int
			json.Unmarshal(w.Status.Active, &active)
			ready = fmt.Sprintf("%d/%d", w.Status.Succeeded, want)
			switch {
			case w.Status.Succeeded >= want:
				status, r.Level = "concluído", LevelOK
			case w.Status.Failed > 0 && active == 0:
				status, r.Level, r.Note = fmt.Sprintf("falhou (%d)", w.Status.Failed), LevelErr, "o job falhou: veja os logs dos pods (enter)"
			case active > 0:
				status, r.Level = "rodando", LevelWarn
			default:
				status = "esperando"
			}
		case "CronJob":
			r.Kind, kindLabel = "cronjob", "cronjob"
			img = w.Spec.JobTemplate.Spec.Template.image()
			r.Selector = "" // os pods são dos jobs que ele cria
			ready = w.Spec.Schedule
			var active []json.RawMessage
			json.Unmarshal(w.Status.Active, &active)
			switch {
			case w.Spec.Suspend != nil && *w.Spec.Suspend:
				status = "suspenso"
			case len(active) > 0:
				status, r.Level = "rodando agora", LevelWarn
			case w.Status.LastScheduleTime != nil:
				status, r.Level = "última há "+Age(*w.Status.LastScheduleTime, now), LevelOK
			default:
				status = "nunca rodou"
			}
		default:
			continue
		}
		r.Cells = []string{kindLabel, r.Namespace, r.Name, ready, status, img, Age(w.Metadata.CreationTimestamp, now)}
		t.Rows = append(t.Rows, r)
	}
	sort.SliceStable(t.Rows, func(i, j int) bool {
		a, b := t.Rows[i], t.Rows[j]
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		if a.Cells[0] != b.Cells[0] {
			return workloadOrder[kindName(a.Kind)] < workloadOrder[kindName(b.Kind)]
		}
		return a.Name < b.Name
	})
	return t, nil
}

func kindName(k string) string {
	return map[string]string{"deployment": "Deployment", "statefulset": "StatefulSet", "daemonset": "DaemonSet",
		"job": "Job", "cronjob": "CronJob"}[k]
}

// ---- services ----

type service struct {
	Kind     string `json:"kind"`
	Metadata meta   `json:"metadata"`
	Spec     struct {
		Type         string            `json:"type"`
		ClusterIP    string            `json:"clusterIP"`
		ExternalName string            `json:"externalName"`
		ExternalIPs  []string          `json:"externalIPs"`
		Selector     map[string]string `json:"selector"`
		Ports        []struct {
			Name       string          `json:"name"`
			Port       int             `json:"port"`
			TargetPort json.RawMessage `json:"targetPort"`
			NodePort   int             `json:"nodePort"`
			Protocol   string          `json:"protocol"`
		} `json:"ports"`
	} `json:"spec"`
	Status struct {
		LoadBalancer struct {
			Ingress []struct {
				IP       string `json:"ip"`
				Hostname string `json:"hostname"`
			} `json:"ingress"`
		} `json:"loadBalancer"`
	} `json:"status"`
	// EndpointSlice
	Endpoints []struct {
		Conditions struct {
			Ready *bool `json:"ready"`
		} `json:"conditions"`
	} `json:"endpoints"`
}

// Services lista os services com quantos pods prontos atendem cada um.
func Services(ctx context.Context, kctx, ns string) (Table, error) {
	items, err := getList(ctx, kctx, ns, "services,endpointslices.discovery.k8s.io")
	if err != nil {
		return Table{}, err
	}
	return parseServices(items, time.Now())
}

func parseServices(items []json.RawMessage, now time.Time) (Table, error) {
	t := Table{Columns: []string{"NAMESPACE", "NOME", "TIPO", "CLUSTER-IP", "EXTERNO", "PORTAS", "PODS", "IDADE"}, StatusCol: 6}
	type count struct{ ready, total int }
	pods := map[string]*count{} // namespace/serviço
	var svcs []service
	for _, raw := range items {
		var s service
		if err := json.Unmarshal(raw, &s); err != nil {
			return t, err
		}
		switch s.Kind {
		case "Service":
			svcs = append(svcs, s)
		case "EndpointSlice":
			key := s.Metadata.Namespace + "/" + s.Metadata.Labels["kubernetes.io/service-name"]
			c := pods[key]
			if c == nil {
				c = &count{}
				pods[key] = c
			}
			for _, e := range s.Endpoints {
				c.total++
				if e.Conditions.Ready == nil || *e.Conditions.Ready {
					c.ready++
				}
			}
		}
	}
	for _, s := range svcs {
		r := Row{Kind: "service", Namespace: s.Metadata.Namespace, Name: s.Metadata.Name, Selector: selectorText(s.Spec.Selector)}
		var ports []string
		for _, p := range s.Spec.Ports {
			r.Ports = append(r.Ports, p.Port)
			txt := strconv.Itoa(p.Port)
			if tp := strings.Trim(string(p.TargetPort), `"`); tp != "" && tp != txt {
				txt += "→" + tp
			}
			if p.NodePort != 0 {
				txt += ":" + strconv.Itoa(p.NodePort)
			}
			if p.Protocol != "" && p.Protocol != "TCP" {
				txt += "/" + p.Protocol
			}
			ports = append(ports, txt)
		}
		var ext []string
		for _, in := range s.Status.LoadBalancer.Ingress {
			ext = append(ext, in.IP+in.Hostname)
		}
		ext = append(ext, s.Spec.ExternalIPs...)
		if s.Spec.ExternalName != "" {
			ext = append(ext, s.Spec.ExternalName)
		}
		extTxt := strings.Join(ext, ",")
		if extTxt == "" {
			extTxt = "-"
		}
		podsTxt := "-"
		c := pods[r.Namespace+"/"+r.Name]
		switch {
		case s.Spec.Type == "ExternalName":
			podsTxt = "externo"
		case c != nil && c.total > 0:
			podsTxt = fmt.Sprintf("%d/%d", c.ready, c.total)
			r.Level = LevelOK
			if c.ready == 0 {
				r.Level, r.Note = LevelErr, "nenhum pod pronto atrás deste service"
			} else if c.ready < c.total {
				r.Level, r.Note = LevelWarn, "parte dos pods não está pronta"
			}
		case len(s.Spec.Selector) > 0:
			podsTxt, r.Level, r.Note = "nenhum", LevelErr, "o seletor não pega nenhum pod: o tráfego não chega a lugar nenhum"
		}
		r.Cells = []string{r.Namespace, r.Name, s.Spec.Type, s.Spec.ClusterIP, extTxt, strings.Join(ports, ","), podsTxt,
			Age(s.Metadata.CreationTimestamp, now)}
		t.Rows = append(t.Rows, r)
	}
	sortRows(t.Rows)
	return t, nil
}

// ---- ingress (Ingress padrão e IngressRoute do Traefik) ----

type ingress struct {
	Kind     string `json:"kind"`
	Metadata meta   `json:"metadata"`
	Spec     struct {
		IngressClassName string          `json:"ingressClassName"`
		DefaultBackend   *ingressBackend `json:"defaultBackend"`
		TLS              json.RawMessage `json:"tls"` // lista no Ingress, objeto no IngressRoute
		Rules            []struct {
			Host string `json:"host"`
			HTTP *struct {
				Paths []struct {
					Path    string         `json:"path"`
					Backend ingressBackend `json:"backend"`
				} `json:"paths"`
			} `json:"http"`
		} `json:"rules"`
		// IngressRoute (traefik)
		EntryPoints []string `json:"entryPoints"`
		Routes      []struct {
			Match    string `json:"match"`
			Services []struct {
				Name      string          `json:"name"`
				Namespace string          `json:"namespace"`
				Kind      string          `json:"kind"`
				Port      json.RawMessage `json:"port"`
			} `json:"services"`
		} `json:"routes"`
	} `json:"spec"`
}

type ingressBackend struct {
	Service *struct {
		Name string `json:"name"`
		Port struct {
			Number int    `json:"number"`
			Name   string `json:"name"`
		} `json:"port"`
	} `json:"service"`
}

// Ingresses lista as regras de Ingress e, se o Traefik estiver instalado, de
// IngressRoute; cada caminho vira uma linha, com o service de destino conferido.
func Ingresses(ctx context.Context, kctx, ns string) (Table, error) {
	items, err := getList(ctx, kctx, ns, "ingresses.networking.k8s.io,services")
	if err != nil {
		return Table{}, err
	}
	// IngressRoute só existe com o Traefik; sem ele, segue só com os Ingress
	if routes, err := getList(ctx, kctx, ns, "ingressroutes.traefik.io"); err == nil {
		items = append(items, routes...)
	}
	return parseIngresses(items, time.Now())
}

var (
	hostRe = regexp.MustCompile("Host(?:SNI)?\\(([^)]*)\\)")
	pathRe = regexp.MustCompile("Path(?:Prefix)?\\(([^)]*)\\)")
	tickRe = regexp.MustCompile("`([^`]*)`")
)

// matchParts tira os hosts e caminhos de uma regra do Traefik:
// Host(`a.com`) && PathPrefix(`/api`) → "a.com", "/api".
func matchParts(match string) (hosts, paths string) {
	pick := func(re *regexp.Regexp) string {
		var out []string
		for _, m := range re.FindAllStringSubmatch(match, -1) {
			for _, t := range tickRe.FindAllStringSubmatch(m[1], -1) {
				out = append(out, t[1])
			}
		}
		return strings.Join(out, ",")
	}
	return pick(hostRe), pick(pathRe)
}

func parseIngresses(items []json.RawMessage, now time.Time) (Table, error) {
	t := Table{Columns: []string{"TIPO", "NAMESPACE", "NOME", "HOST", "CAMINHO", "DESTINO", "IDADE"}, StatusCol: 5}
	svcPorts := map[string]map[string]bool{} // namespace/serviço → portas (número e nome)
	var ings []ingress
	for _, raw := range items {
		var in ingress
		if err := json.Unmarshal(raw, &in); err != nil {
			return t, err
		}
		if in.Kind == "Service" {
			var s service
			json.Unmarshal(raw, &s)
			ports := map[string]bool{}
			for _, p := range s.Spec.Ports {
				ports[strconv.Itoa(p.Port)] = true
				if p.Name != "" {
					ports[p.Name] = true
				}
			}
			svcPorts[s.Metadata.Namespace+"/"+s.Metadata.Name] = ports
			continue
		}
		ings = append(ings, in)
	}
	// check confere o destino: o service existe? e a porta?
	check := func(r *Row, ns, name, port string) string {
		dest := name
		if port != "" {
			dest += ":" + port
		}
		ports, ok := svcPorts[ns+"/"+name]
		switch {
		case !ok:
			r.Level, r.Note = LevelErr, "o service "+ns+"/"+name+" não existe: essa rota não chega a lugar nenhum"
			return dest + " (não existe)"
		case port != "" && !ports[port]:
			r.Level, r.Note = LevelErr, "o service "+name+" não tem a porta "+port
			return dest + " (porta não existe)"
		}
		if r.Level == LevelNone {
			r.Level = LevelOK
		}
		return dest
	}
	for _, in := range ings {
		age := Age(in.Metadata.CreationTimestamp, now)
		ns := in.Metadata.Namespace
		switch in.Kind {
		case "Ingress":
			tls := map[string]bool{}
			var tlsList []struct {
				Hosts []string `json:"hosts"`
			}
			json.Unmarshal(in.Spec.TLS, &tlsList)
			for _, x := range tlsList {
				for _, h := range x.Hosts {
					tls[h] = true
				}
			}
			add := func(host, path string, b ingressBackend) {
				r := Row{Kind: "ingress", Namespace: ns, Name: in.Metadata.Name}
				dest := "-"
				if b.Service != nil {
					port := b.Service.Port.Name
					if b.Service.Port.Number != 0 {
						port = strconv.Itoa(b.Service.Port.Number)
					}
					dest = check(&r, ns, b.Service.Name, port)
				}
				if host == "" {
					host = "*"
				} else if tls[host] {
					host += " (tls)"
				}
				if path == "" {
					path = "/"
				}
				r.Cells = []string{"ingress", ns, r.Name, host, path, dest, age}
				t.Rows = append(t.Rows, r)
			}
			for _, rule := range in.Spec.Rules {
				if rule.HTTP == nil {
					continue
				}
				for _, p := range rule.HTTP.Paths {
					add(rule.Host, p.Path, p.Backend)
				}
			}
			if in.Spec.DefaultBackend != nil {
				add("", "(padrão)", *in.Spec.DefaultBackend)
			}
		case "IngressRoute":
			for _, route := range in.Spec.Routes {
				hosts, paths := matchParts(route.Match)
				if hosts == "" {
					hosts = "*"
				} else if len(in.Spec.TLS) > 0 && string(in.Spec.TLS) != "null" {
					hosts += " (tls)"
				}
				if paths == "" {
					paths = "/"
				}
				for _, s := range route.Services {
					r := Row{Kind: "ingressroutes.traefik.io", Namespace: ns, Name: in.Metadata.Name}
					dest := s.Name
					if s.Kind == "" || s.Kind == "Service" {
						sns := ns
						if s.Namespace != "" {
							sns = s.Namespace
						}
						dest = check(&r, sns, s.Name, strings.Trim(string(s.Port), `"`))
					}
					r.Cells = []string{"route", ns, r.Name, hosts, paths, dest, age}
					t.Rows = append(t.Rows, r)
				}
			}
		}
	}
	sortRows(t.Rows)
	return t, nil
}

// ---- events ----

type event struct {
	Metadata       meta      `json:"metadata"`
	Type           string    `json:"type"`
	Reason         string    `json:"reason"`
	Message        string    `json:"message"`
	Count          int       `json:"count"`
	LastTimestamp  time.Time `json:"lastTimestamp"`
	EventTime      time.Time `json:"eventTime"`
	InvolvedObject struct {
		Kind      string `json:"kind"`
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"involvedObject"`
	Series *struct {
		Count            int       `json:"count"`
		LastObservedTime time.Time `json:"lastObservedTime"`
	} `json:"series"`
}

// Events lista os eventos recentes: avisos (Warning) primeiro, depois os mais novos.
func Events(ctx context.Context, kctx, ns string) (Table, error) {
	items, err := getList(ctx, kctx, ns, "events")
	if err != nil {
		return Table{}, err
	}
	return parseEvents(items, time.Now())
}

func parseEvents(items []json.RawMessage, now time.Time) (Table, error) {
	t := Table{Columns: []string{"QUANDO", "TIPO", "NAMESPACE", "OBJETO", "MOTIVO", "VEZES", "MENSAGEM"}, StatusCol: 1}
	type ev struct {
		row  Row
		when time.Time
		warn bool
	}
	var evs []ev
	for _, raw := range items {
		var e event
		if err := json.Unmarshal(raw, &e); err != nil {
			return t, err
		}
		when := e.LastTimestamp
		count := e.Count
		if e.Series != nil {
			when, count = e.Series.LastObservedTime, max(count, e.Series.Count)
		}
		if when.IsZero() {
			when = e.EventTime
		}
		if when.IsZero() {
			when = e.Metadata.CreationTimestamp
		}
		obj := strings.ToLower(e.InvolvedObject.Kind) + "/" + e.InvolvedObject.Name
		r := Row{Kind: strings.ToLower(e.InvolvedObject.Kind), Namespace: e.InvolvedObject.Namespace, Name: e.InvolvedObject.Name}
		if r.Namespace == "" {
			r.Namespace = e.Metadata.Namespace
		}
		warn := e.Type == "Warning"
		if warn {
			r.Level, r.Note = LevelWarn, e.Message
		}
		r.Cells = []string{Age(when, now), e.Type, r.Namespace, obj, e.Reason, strconv.Itoa(max(count, 1)),
			strings.Join(strings.Fields(e.Message), " ")}
		evs = append(evs, ev{r, when, warn})
	}
	sort.SliceStable(evs, func(i, j int) bool {
		if evs[i].warn != evs[j].warn {
			return evs[i].warn
		}
		return evs[i].when.After(evs[j].when)
	})
	for _, e := range evs {
		t.Rows = append(t.Rows, e.row)
	}
	return t, nil
}

// ---- describe e yaml de qualquer recurso ----

// DescribeObj devolve o kubectl describe do recurso (só leitura).
func DescribeObj(ctx context.Context, kctx, ns, kind, name string) (string, error) {
	args := append(base(kctx), "describe", kind, name)
	if ns != "" {
		args = append(args, "-n", ns)
	}
	out, err := run(ctx, args...)
	return string(out), err
}

// YAML devolve o recurso como YAML (kubectl get -o yaml).
func YAML(ctx context.Context, kctx, ns, kind, name string) (string, error) {
	args := append(base(kctx), "get", kind, name, "-o", "yaml")
	if ns != "" {
		args = append(args, "-n", ns)
	}
	out, err := run(ctx, args...)
	return string(out), err
}

// PodsSelected é como Pods, mas só os pods que batem com o seletor (k=v,…).
func PodsSelected(ctx context.Context, kctx, ns, selector string) ([]Pod, error) {
	args := append(base(kctx), "get", "pods", "-o", "json", "-l", selector)
	if ns == "" {
		args = append(args, "--all-namespaces")
	} else {
		args = append(args, "-n", ns)
	}
	out, err := run(ctx, args...)
	if err != nil {
		return nil, err
	}
	return parsePods(out)
}

// ---- config (configmaps e secrets) ----

type configObj struct {
	Kind     string            `json:"kind"`
	Metadata meta              `json:"metadata"`
	Type     string            `json:"type"`
	Data     map[string]any    `json:"data"`
	Binary   map[string]string `json:"binaryData"`
}

// Config lista configmaps e secrets. Dos secrets, só os nomes das chaves.
func Config(ctx context.Context, kctx, ns string) (Table, error) {
	items, err := getList(ctx, kctx, ns, "configmaps,secrets")
	if err != nil {
		return Table{}, err
	}
	return parseConfig(items, time.Now())
}

func parseConfig(items []json.RawMessage, now time.Time) (Table, error) {
	t := Table{Columns: []string{"TIPO", "NAMESPACE", "NOME", "DETALHE", "CHAVES", "IDADE"}, StatusCol: -1}
	for _, raw := range items {
		var o configObj
		if err := json.Unmarshal(raw, &o); err != nil {
			return t, err
		}
		var keys []string
		for k := range o.Data {
			keys = append(keys, k)
		}
		for k := range o.Binary {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		r := Row{Namespace: o.Metadata.Namespace, Name: o.Metadata.Name}
		kind, detail := "configmap", "-"
		if o.Kind == "Secret" {
			kind = "secret"
			detail = strings.TrimPrefix(strings.TrimPrefix(o.Type, "kubernetes.io/"), "helm.sh/")
		}
		r.Kind = kind
		keyTxt := fmt.Sprintf("%d", len(keys))
		if len(keys) > 0 {
			keyTxt += ": " + strings.Join(keys, ", ")
		}
		r.Cells = []string{kind, r.Namespace, r.Name, detail, keyTxt, Age(o.Metadata.CreationTimestamp, now)}
		t.Rows = append(t.Rows, r)
	}
	sort.SliceStable(t.Rows, func(i, j int) bool {
		a, b := t.Rows[i], t.Rows[j]
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind // configmaps antes dos secrets
		}
		return a.Name < b.Name
	})
	return t, nil
}

var yamlKeyRe = regexp.MustCompile(`^(\s+)([^:#\s][^:]*):\s*(.*)$`)

// MaskSecretYAML esconde os valores de data/stringData no YAML de um Secret
// (fica o nome da chave e o tamanho), pra não mostrar senha na tela.
// A annotation last-applied-configuration, que repete o secret inteiro, também some.
func MaskSecretYAML(y string) string {
	lines := strings.Split(y, "\n")
	var out []string
	section := ""    // data / stringData (ou outra seção de topo)
	skipIndent := -1 // pulando um valor de várias linhas (bloco | ou a annotation)
	for _, l := range lines {
		indent := len(l) - len(strings.TrimLeft(l, " "))
		if skipIndent >= 0 {
			if strings.TrimSpace(l) == "" || indent > skipIndent {
				continue
			}
			skipIndent = -1
		}
		if indent == 0 && strings.TrimSpace(l) != "" {
			section = strings.TrimSuffix(strings.TrimSpace(l), ":")
		}
		if strings.Contains(l, "kubectl.kubernetes.io/last-applied-configuration") {
			out = append(out, strings.Repeat(" ", indent)+"kubectl.kubernetes.io/last-applied-configuration: (oculto: repete o secret)")
			skipIndent = indent
			continue
		}
		if (section == "data" || section == "stringData") && indent > 0 {
			if m := yamlKeyRe.FindStringSubmatch(l); m != nil && len(m[1]) == 2 {
				v := strings.TrimSpace(m[3])
				size := fmt.Sprint(len(v)) + " caracteres"
				if v == "|" || v == "|-" || v == ">" || v == ">-" {
					skipIndent = indent
					size = "várias linhas"
				}
				out = append(out, m[1]+m[2]+": ••• oculto ("+size+"; e edita pra ver)")
				continue
			}
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// Deployments lista só os deployments (sem a coluna de tipo).
func Deployments(ctx context.Context, kctx, ns string) (Table, error) {
	items, err := getList(ctx, kctx, ns, "deployments")
	if err != nil {
		return Table{}, err
	}
	t, err := parseWorkloads(items, time.Now())
	return dropFirstCol(t), err
}

// dropFirstCol tira a primeira coluna (o tipo, quando a tabela só tem um).
func dropFirstCol(t Table) Table {
	if len(t.Columns) == 0 {
		return t
	}
	t.Columns = t.Columns[1:]
	if t.StatusCol >= 0 {
		t.StatusCol--
	}
	for i := range t.Rows {
		t.Rows[i].Cells = t.Rows[i].Cells[1:]
	}
	return t
}
