package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mtsh/internal/kube"
	"mtsh/internal/session"
)

// Clusters Kubernetes: os contextos do kubeconfig viram cards (linha Clusters
// do menu). Cada um abre numa aba de terminal (o shell da pessoa, com o kubectl
// já apontando pro cluster) e o alt+v troca pra visualização com os namespaces
// e os pods, como o alt+s troca o SSH pelo SFTP. Shell e logs de um pod abrem
// em abas de terminal próprias.
//
// Tudo passa pelo kubectl da máquina. Nada aqui altera o cluster: só lista,
// descreve, lê logs e abre o shell que a pessoa pediu.

const kubeGlyph = "☸"

// A lista se atualiza sozinha a cada kubeRefresh. Em cluster grande (kubectl
// demorando ou lista enorme) o intervalo cresce, até kubeRefreshMax, pra não
// ficar martelando a API.
const (
	kubeRefresh    = 3 * time.Second
	kubeRefreshMax = 30 * time.Second
)

// kubeInterval é o intervalo de atualização pra quem levou took pra carregar n linhas.
func kubeInterval(took time.Duration, n int) time.Duration {
	d := max(kubeRefresh, 5*took)
	if n > 500 {
		d = max(d, 10*time.Second)
	}
	return min(d, kubeRefreshMax).Round(time.Second)
}

type kubeContextsMsg struct {
	ctxs []kube.Context
	err  error
}

type kubeNSMsg struct {
	v   *kubeView
	ns  []string
	err error
}

type kubePodsMsg struct {
	v    *kubeView
	ns   string // namespace pedido ("" = todos)
	sel  string // seletor pedido ("" = todos os pods)
	pods []kube.Pod
	err  error
	took time.Duration
}

type kubeTickMsg struct{ v *kubeView }

type kubeDescribeMsg struct {
	v              *kubeView
	title          string
	text           string
	err            error
	kind, ns, name string
	yaml           bool
}

// loadKubeContexts lê os contextos do kubeconfig (não fala com cluster nenhum).
func loadKubeContexts() tea.Msg {
	if !kube.Available() {
		return kubeContextsMsg{err: errNoKubectl}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cs, err := kube.Contexts(ctx)
	return kubeContextsMsg{cs, err}
}

var errNoKubectl = fmt.Errorf("kubectl não encontrado")

// kubeView é uma aba de cluster.
type kubeView struct {
	kctx   kube.Context
	on     bool // mostrando a visualização (senão, o terminal)
	closed bool
	focus  int // 0 namespaces, 1 pods

	nss          []string // namespaces do cluster
	nsLoaded     bool
	ns           string // namespace mostrado ("" = todos)
	nsSel, nsOff int    // lista (0 = "todos")

	view int // o que a direita mostra: kvPods, kvDeployments…

	pods     []kube.Pod
	podsNS   string // de qual namespace são os pods mostrados
	podsAt   time.Time
	loading  bool
	sel, off int

	// pods de um workload/service (enter numa linha): seletor e de onde veio
	podSel, podSelNS, podSelLabel string

	table      kube.Table // a tabela das outras vistas
	tableView  int        // de qual vista é a tabela
	tableNS    string
	tableAt    time.Time
	tSel, tOff int
	showSystem bool // RBAC: mostra também os bindings do próprio kubernetes

	every time.Duration // intervalo de atualização atual (ver kubeInterval)

	filter    string // busca (/) na lista da direita
	filtering bool   // digitando a busca

	msg    string
	msgErr bool

	lastClick time.Time
}

func (v *kubeView) say(text string, isErr bool) { v.msg, v.msgErr = text, isErr }

// nsRows são as linhas da lista de namespaces: "todos" e depois cada um.
func (v *kubeView) nsRows() []string { return append([]string{""}, v.nss...) }

// currentKube é a visualização do cluster, quando é ela que está na tela.
func (m *Model) currentKube() *kubeView {
	s := m.current()
	if s == nil {
		return nil
	}
	if v := m.kubeVis[s]; v != nil && v.on {
		return v
	}
	return nil
}

// clusterSession é a aba de terminal do cluster (nil se não estiver aberta).
func (m *Model) clusterSession(kctx string) *session.Session {
	for _, s := range m.sessions {
		if k := m.kubeSess[s]; k != nil && k.term && k.kctx == kctx {
			return s
		}
	}
	return nil
}

func (m *Model) kubeTabOpen(name string) bool {
	s := m.clusterSession(name)
	if s == nil {
		return false
	}
	done, _ := s.Exited()
	return !done
}

// openKube abre o cluster numa aba de terminal (ou vai pra aba dele, se já estiver aberta).
func (m *Model) openKube(c kube.Context) tea.Cmd {
	if s := m.clusterSession(c.Name); s != nil {
		m.tab = m.indexOf(s)
		return nil
	}
	s, err := m.spawnKube(kubeSession{kctx: c.Name, term: true})
	if err != nil {
		m.say(err.Error(), true)
		return nil
	}
	v := &kubeView{kctx: c, ns: c.Namespace, focus: 1}
	if v.ns == "" {
		v.ns = "default"
	}
	m.kubeVis[s] = v
	m.sessions = append(m.sessions, s)
	m.tab = len(m.sessions)
	m.toast = ""
	return tea.Batch(listen(s), kubeTick(v))
}

// toggleKubeVisual troca entre o terminal e a visualização do cluster (alt+v).
func (m *Model) toggleKubeVisual(s *session.Session) tea.Cmd {
	v := m.kubeVis[s]
	if v == nil {
		return nil
	}
	v.on = !v.on
	if !v.on {
		return nil
	}
	var cmds []tea.Cmd
	if !v.nsLoaded {
		v.say("conectando em "+v.kctx.Name+"…", false)
		cmds = append(cmds, kubeLoadNS(v))
	}
	return tea.Batch(append(cmds, m.kubeLoad(v))...)
}

// forgetKube solta o que o mtsh guardava de uma aba de cluster/pod que fechou.
func (m *Model) forgetKube(s *session.Session) {
	if k := m.kubeSess[s]; k != nil && k.kubeconfig != "" {
		os.Remove(k.kubeconfig)
	}
	if v := m.kubeVis[s]; v != nil {
		v.closed = true
	}
	delete(m.kubeSess, s)
	delete(m.kubeVis, s)
}

func kubeLoadNS(v *kubeView) tea.Cmd {
	kctx := v.kctx.Name
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		ns, err := kube.Namespaces(ctx, kctx)
		return kubeNSMsg{v, ns, err}
	}
}

// kubeLoad carrega o que a vista atual mostra.
func (m *Model) kubeLoad(v *kubeView) tea.Cmd {
	if v.view == kvPods {
		return m.kubeLoadPods(v)
	}
	return m.kubeLoadTable(v)
}

func (m *Model) kubeLoadPods(v *kubeView) tea.Cmd {
	if v.loading {
		return nil
	}
	v.loading = true
	kctx, ns, sel := v.kctx.Name, v.ns, v.podSel
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		start := time.Now()
		if sel != "" {
			pods, err := kube.PodsSelected(ctx, kctx, v.podSelNS, sel)
			return kubePodsMsg{v, ns, sel, pods, err, time.Since(start)}
		}
		pods, err := kube.Pods(ctx, kctx, ns)
		return kubePodsMsg{v, ns, sel, pods, err, time.Since(start)}
	}
}

func kubeTick(v *kubeView) tea.Cmd {
	every := v.every
	if every == 0 {
		every = kubeRefresh
	}
	return tea.Tick(every, func(time.Time) tea.Msg { return kubeTickMsg{v} })
}

func (m *Model) onKubeMsg(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case kubeContextsMsg:
		m.kubeLoaded = true
		m.kubeCtxs, m.kubeErr = msg.ctxs, ""
		if msg.err != nil {
			m.kubeErr = msg.err.Error()
		}
	case kubeNSMsg:
		v := msg.v
		if v.closed {
			return nil
		}
		if msg.err != nil {
			v.say("não deu pra listar os namespaces: "+msg.err.Error(), true)
			return nil
		}
		v.nss, v.nsLoaded = msg.ns, true
		v.nsSel = 0
		for i, n := range v.nsRows() {
			if n == v.ns {
				v.nsSel = i
			}
		}
	case kubePodsMsg:
		v := msg.v
		v.loading = false
		if v.closed {
			return nil
		}
		if v.view != kvPods {
			return m.kubeLoad(v)
		}
		if msg.ns != v.ns || msg.sel != v.podSel { // mudou enquanto carregava: pede de novo
			return m.kubeLoadPods(v)
		}
		if msg.err != nil {
			v.say(msg.err.Error(), true)
			return nil
		}
		// mantém o mesmo pod selecionado quando a lista muda
		cur := ""
		if shown := v.shownPods(); v.sel < len(shown) {
			cur = shown[v.sel].Namespace + "/" + shown[v.sel].Name
		}
		v.pods, v.podsNS, v.podsAt = msg.pods, msg.ns, time.Now()
		v.every = kubeInterval(msg.took, len(msg.pods))
		if msg.sel != "" {
			v.podsNS = v.podSelNS
		}
		shown := v.shownPods()
		v.sel = min(v.sel, max(0, len(shown)-1))
		for i, p := range shown {
			if p.Namespace+"/"+p.Name == cur {
				v.sel = i
			}
		}
		if v.msgErr || strings.HasPrefix(v.msg, "conectando") {
			v.say("", false)
		}
	case kubeTickMsg:
		v := msg.v
		if v.closed {
			return nil
		}
		// só atualiza a aba que está na tela; as outras esperam a vez
		if m.currentKube() == v && m.modal == nil {
			return tea.Batch(m.kubeLoad(v), kubeTick(v))
		}
		return kubeTick(v)
	case kubeDescribeMsg:
		if msg.v.closed {
			return nil
		}
		if msg.err != nil {
			msg.v.say(msg.title+": "+msg.err.Error(), true)
			return nil
		}
		msg.v.say("", false)
		vm := &valueModal{title: msg.title, text: msg.text, wide: true}
		if msg.yaml {
			v, kind, ns, name := msg.v, msg.kind, msg.ns, msg.name
			vm.onEdit = func(m *Model) tea.Cmd { m.askKubeEdit(v, kind, ns, name); return nil }
		}
		m.modal = vm
	case kubeTableMsg:
		return m.onKubeTable(msg)
	case kubeActionMsg:
		return m.onKubeAction(msg)
	}
	return nil
}

// ---- teclado da aba ----

func (m *Model) kubeKey(v *kubeView, k tea.KeyMsg) tea.Cmd {
	key := k.String()
	if v.filtering {
		switch {
		case key == "esc":
			v.setFilter("")
			v.filtering = false
			return nil
		case key == "enter":
			v.filtering = false
			return nil
		case key == "backspace":
			if r := []rune(v.filter); len(r) > 0 {
				v.setFilter(string(r[:len(r)-1]))
			}
			return nil
		case k.Type == tea.KeyRunes || k.Type == tea.KeySpace:
			v.setFilter(v.filter + string(k.Runes))
			return nil
		}
		// setas e afins: navega na lista filtrada sem sair da busca
	}
	if v.focus == 1 && k.Type == tea.KeyRunes && len(k.Runes) > 0 && k.Runes[0] == '/' && !k.Paste {
		// "/" começa a busca; o que veio junto (digitação rápida) já entra nela
		v.filtering = true
		v.setFilter(string(k.Runes[1:]))
		return nil
	}
	if key == "esc" && v.filter != "" {
		v.setFilter("")
		return nil
	}
	switch key {
	case "ctrl+b":
		m.tab = 0
		return nil
	case "tab", "shift+tab":
		v.focus = 1 - v.focus
		return nil
	case "esc":
		if v.focus == 1 && v.view == kvPods && v.podSel != "" {
			// pods de um workload: o esc volta pra lista de onde veio
			v.podSel, v.podSelNS, v.podSelLabel = "", "", ""
			v.view, v.sel, v.off = v.tableView, 0, 0
			return m.kubeLoad(v)
		}
		if v.focus == 1 {
			v.focus = 0
			return nil
		}
		v.on = false // dos namespaces, o esc volta pro terminal
		return nil
	case "ctrl+w":
		if s := m.current(); s != nil {
			m.askCloseTab(s)
		}
		return nil
	case "r", "ctrl+r":
		v.say("atualizando…", false)
		return tea.Batch(kubeLoadNS(v), m.kubeLoad(v))
	}
	if len(key) == 1 && key >= "1" && key <= fmt.Sprint(len(kubeViews)) {
		return m.kubeSetView(v, int(key[0]-'1'))
	}
	// do lado direito, ← → andam pelas listas como abas (o tab é que vai pros namespaces)
	if v.focus == 1 {
		n := len(kubeViews)
		switch key {
		case "left", "h":
			return m.kubeSetView(v, (v.view+n-1)%n)
		case "right", "l":
			return m.kubeSetView(v, (v.view+1)%n)
		}
	}
	if v.focus == 0 {
		return m.kubeNSKey(v, key)
	}
	if v.view != kvPods {
		return m.kubeTableKey(v, key)
	}
	return m.kubePodKey(v, key)
}

func (m *Model) kubeNSKey(v *kubeView, key string) tea.Cmd {
	rows := v.nsRows()
	n := m.kubeListH()
	old := v.nsSel
	switch key {
	case "up", "k":
		v.nsSel--
	case "down", "j":
		v.nsSel++
	case "pgup":
		v.nsSel -= n
	case "pgdown":
		v.nsSel += n
	case "home", "g":
		v.nsSel = 0
	case "end", "G":
		v.nsSel = len(rows) - 1
	case "enter":
		v.focus = 1
		return nil
	}
	v.nsSel = max(0, min(len(rows)-1, v.nsSel))
	v.nsOff = scrollInto(v.nsSel, v.nsOff, n)
	if v.nsSel != old {
		return m.kubeSetNS(v, rows[v.nsSel])
	}
	return nil
}

// kubeSetNS mostra os pods de outro namespace ("" = todos).
func (m *Model) kubeSetNS(v *kubeView, ns string) tea.Cmd {
	if ns == v.ns {
		return nil
	}
	v.ns, v.sel, v.off, v.tSel, v.tOff = ns, 0, 0, 0, 0
	v.podSel, v.podSelNS, v.podSelLabel = "", "", ""
	return m.kubeLoad(v)
}

func (m *Model) kubePodKey(v *kubeView, key string) tea.Cmd {
	n := m.kubePodsH()
	switch key {
	case "up", "k":
		v.sel--
	case "down", "j":
		v.sel++
	case "pgup":
		v.sel -= n
	case "pgdown":
		v.sel += n
	case "home", "g":
		v.sel = 0
	case "end", "G":
		v.sel = len(v.shownPods()) - 1
	}
	pods := v.shownPods()
	v.sel = max(0, min(len(pods)-1, v.sel))
	v.off = scrollInto(v.sel, v.off, n)
	if v.sel >= len(pods) {
		return nil
	}
	p := pods[v.sel]
	switch key {
	case "enter":
		m.modal = newKubePodMenu(v, p)
	case "s":
		return m.kubeShell(v, p)
	case "L":
		return m.kubeLogs(v, p)
	case "d":
		return kubeDescribe(v, "pod", p.Namespace, p.Name, false)
	case "v":
		return kubeDescribe(v, "pod", p.Namespace, p.Name, true)
	case "e":
		m.askKubeEdit(v, "pod", p.Namespace, p.Name)
	case "x", "delete":
		m.askKubeDeletePod(v, p)
	case "f":
		m.modal = newKubeForwardModal(v, p.Namespace, "pod/"+p.Name, p.Name, p.Ports)
	case "p":
		return m.kubePrevLogs(v, p)
	case "y":
		return copyCmd(p.Name)
	}
	return nil
}

// scrollInto ajusta a primeira linha à vista (off) pra sel aparecer em n linhas.
func scrollInto(sel, off, n int) int {
	if sel < off {
		return sel
	}
	if sel >= off+n {
		return sel - n + 1
	}
	return off
}

// kubeDescribe mostra o describe (ou o YAML) de um recurso numa janela.
func kubeDescribe(v *kubeView, kind, ns, name string, yaml bool) tea.Cmd {
	title := "describe " + kind + "/" + name
	if yaml {
		title = kind + "/" + name + ".yaml"
	}
	v.say(title+"…", false)
	kctx := v.kctx.Name
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var text string
		var err error
		if yaml {
			text, err = kube.YAML(ctx, kctx, ns, kind, name)
			if kind == "secret" {
				text = kube.MaskSecretYAML(text) // valores só no e (editar)
			}
		} else {
			text, err = kube.DescribeObj(ctx, kctx, ns, kind, name)
		}
		return kubeDescribeMsg{v, title, text, err, kind, ns, name, yaml}
	}
}

// ---- busca (/) ----

func (v *kubeView) setFilter(f string) {
	v.filter = f
	v.sel, v.off, v.tSel, v.tOff = 0, 0, 0, 0
}

// matches diz se algum dos textos contém a busca (sem diferenciar maiúsculas).
func (v *kubeView) matches(texts ...string) bool {
	if v.filter == "" {
		return true
	}
	q := strings.ToLower(v.filter)
	for _, t := range texts {
		if strings.Contains(strings.ToLower(t), q) {
			return true
		}
	}
	return false
}

// shownPods são os pods que aparecem: todos, ou os que batem com a busca.
func (v *kubeView) shownPods() []kube.Pod {
	if v.filter == "" {
		return v.pods
	}
	var out []kube.Pod
	for _, p := range v.pods {
		if v.matches(p.Name, p.Namespace, p.Status, p.Node) {
			out = append(out, p)
		}
	}
	return out
}
