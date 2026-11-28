package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"
	"github.com/mattn/go-runewidth"

	"mtsh/internal/kube"
)

// Vistas da visualização do cluster (barra no topo, teclas 1-6): pods têm
// tela própria (shell, logs); as outras são tabelas genéricas.

const (
	kvPods = iota
	kvDeployments
	kvServices
	kvIngress
	kvEvents
	kvConfig
	kvStorage
	kvNodes
	kvRBAC
)

var kubeViews = []struct {
	label string
	load  func(ctx context.Context, kctx, ns string) (kube.Table, error)
}{
	{"Pods", nil},
	{"Deployments", kube.Deployments},
	{"Services", kube.Services},
	{"Ingress", kube.Ingresses},
	{"Events", kube.Events},
	{"Config", kube.Config},
	{"Storage", kube.Storage},
	{"Nodes", kube.Nodes}, // do cluster todo: o namespace não muda nada
	{"RBAC", kube.RBAC},
}

// rows são as linhas da tabela que aparecem (no RBAC, sem as do sistema,
// a não ser que a pessoa peça).
func (v *kubeView) rows() []kube.Row {
	if v.tableView != v.view {
		return nil // ainda carregando a vista nova
	}
	out := make([]kube.Row, 0, len(v.table.Rows))
	for _, r := range v.table.Rows {
		if (v.showSystem || !r.System) && v.matches(r.Cells...) {
			out = append(out, r)
		}
	}
	return out
}

func (v *kubeView) hiddenSystem() int {
	if v.showSystem || v.tableView != v.view {
		return 0
	}
	n := 0
	for _, r := range v.table.Rows {
		if r.System {
			n++
		}
	}
	return n
}

type kubeTableMsg struct {
	v     *kubeView
	view  int
	ns    string
	table kube.Table
	err   error
	took  time.Duration
}

func (m *Model) kubeLoadTable(v *kubeView) tea.Cmd {
	if v.loading {
		return nil
	}
	v.loading = true
	kctx, ns, view := v.kctx.Name, v.ns, v.view
	load := kubeViews[view].load
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		start := time.Now()
		t, err := load(ctx, kctx, ns)
		return kubeTableMsg{v, view, ns, t, err, time.Since(start)}
	}
}

// rowKey identifica uma linha pra manter a seleção quando a tabela atualiza.
func rowKey(r kube.Row) string { return strings.Join(r.Cells[:min(len(r.Cells), 6)], "\x00") }

func (m *Model) onKubeTable(msg kubeTableMsg) tea.Cmd {
	v := msg.v
	v.loading = false
	if v.closed {
		return nil
	}
	if msg.view != v.view || msg.ns != v.ns { // mudou enquanto carregava: pede de novo
		return m.kubeLoad(v)
	}
	if msg.err != nil {
		v.say(msg.err.Error(), true)
		return nil
	}
	cur := ""
	if old := v.rows(); v.tSel < len(old) {
		cur = rowKey(old[v.tSel])
	}
	if v.tableView != msg.view {
		v.tSel, v.tOff = 0, 0
	}
	v.table, v.tableView, v.tableNS, v.tableAt = msg.table, msg.view, msg.ns, time.Now()
	v.every = kubeInterval(msg.took, len(msg.table.Rows))
	rows := v.rows()
	v.tSel = min(v.tSel, max(0, len(rows)-1))
	for i, r := range rows {
		if rowKey(r) == cur {
			v.tSel = i
		}
	}
	if v.msgErr || strings.HasPrefix(v.msg, "conectando") || v.msg == "atualizando…" {
		v.say("", false)
	}
	return nil
}

// kubeSetView troca o que a direita mostra (pods, workloads…).
func (m *Model) kubeSetView(v *kubeView, view int) tea.Cmd {
	if view < 0 || view >= len(kubeViews) {
		return nil
	}
	v.podSel, v.podSelNS, v.podSelLabel = "", "", ""
	v.filtering = false // a busca continua valendo na lista nova (ex: "redis" em todas)
	if view == v.view {
		return nil
	}
	v.view = view
	v.sel, v.off = 0, 0
	v.loading = false // o pedido da vista anterior é descartado quando chegar
	return m.kubeLoad(v)
}

// note explica por que a linha selecionada está pintada (vai pro rodapé).
func (v *kubeView) note() string {
	rows := v.rows()
	if v.view == kvPods || v.focus != 1 || v.tSel >= len(rows) {
		return ""
	}
	r := rows[v.tSel]
	if r.Level < kube.LevelWarn {
		return ""
	}
	return r.Note
}

func (m *Model) kubeTableKey(v *kubeView, key string) tea.Cmd {
	if key == "a" && v.view == kvRBAC {
		v.showSystem = !v.showSystem
		v.tSel, v.tOff = 0, 0
		return nil
	}
	rows := v.rows()
	n := m.kubePodsH()
	switch key {
	case "up", "k":
		v.tSel--
	case "down", "j":
		v.tSel++
	case "pgup":
		v.tSel -= n
	case "pgdown":
		v.tSel += n
	case "home", "g":
		v.tSel = 0
	case "end", "G":
		v.tSel = len(rows) - 1
	}
	v.tSel = max(0, min(len(rows)-1, v.tSel))
	v.tOff = scrollInto(v.tSel, v.tOff, n)
	if v.tSel >= len(rows) {
		return nil
	}
	r := rows[v.tSel]
	switch key {
	case "enter":
		if r.Subject != "" {
			return kubeCanI(v, r)
		}
		if r.Selector != "" {
			// pods desse workload/service; esc volta pra cá
			v.podSel, v.podSelNS = r.Selector, r.Namespace
			v.podSelLabel = "deployment " + r.Name
			if v.view == kvServices {
				v.podSelLabel = "service " + r.Name
			}
			v.view, v.sel, v.off = kvPods, 0, 0
			v.loading = false
			return m.kubeLoadPods(v)
		}
		if r.Kind != "" && r.Name != "" {
			return kubeDescribe(v, r.Kind, r.Namespace, r.Name, false)
		}
	case "d":
		return kubeDescribe(v, r.Kind, r.Namespace, r.Name, false)
	case "v":
		return kubeDescribe(v, r.Kind, r.Namespace, r.Name, true)
	case "e":
		m.askKubeEdit(v, r.Kind, r.Namespace, r.Name)
	case "f":
		if r.Kind == "service" {
			m.modal = newKubeForwardModal(v, r.Namespace, "svc/"+r.Name, r.Name, r.Ports)
		}
	case "L":
		if r.Kind == "deployment" && r.Selector != "" {
			return m.startKubeSession(kubeSession{kctx: v.kctx.Name, ns: r.Namespace, pod: r.Name, logs: true,
				selector: r.Selector, selLabel: "deployment " + r.Name})
		}
	case "R":
		if r.Kind == "deployment" {
			m.askKubeRestart(v, r)
		}
	case "S":
		if r.Kind == "deployment" {
			m.modal = newKubeScaleModal(v, r)
		}
	case "y":
		return copyCmd(r.Name)
	}
	return nil
}

// kubeBar é a primeira linha da direita: as vistas (clicáveis) com a atual em
// destaque e quantas linhas ela tem.
func (m Model) kubeBar(v *kubeView, count int, loaded bool) string {
	var b strings.Builder
	for i, kv := range kubeViews {
		label := fmt.Sprintf(" %d %s ", i+1, kv.label)
		var st lipgloss.Style
		switch {
		case i == v.view && v.focus == 1:
			st = lipgloss.NewStyle().Background(cAcc).Foreground(cDark).Bold(true)
		case i == v.view:
			st = lipgloss.NewStyle().Background(cSel).Foreground(cAcc).Bold(true)
		default:
			st = sDim
		}
		if i == v.view && loaded {
			label = fmt.Sprintf(" %d %s · %d ", i+1, kv.label, count)
		}
		b.WriteString(zone.Mark(fmt.Sprintf("kview:%d", i), st.Render(label)))
	}
	if v.view == kvPods && v.podSel != "" {
		b.WriteString(sAcc.Render("  pods de " + v.podSelLabel))
		b.WriteString(sFaint.Render(" (esc volta)"))
	}
	switch {
	case v.filtering:
		b.WriteString(sAcc.Render("  / " + v.filter + "▌"))
		b.WriteString(sFaint.Render(" enter fixa · esc limpa"))
	case v.filter != "":
		b.WriteString(sAcc.Render("  busca: " + v.filter))
		b.WriteString(sFaint.Render(" (esc limpa)"))
	}
	if loaded && v.every > 0 {
		b.WriteString(sFaint.Render(fmt.Sprintf("  ↻ %ds", int(v.every.Seconds()))))
	}
	if n := v.hiddenSystem(); n > 0 && loaded {
		b.WriteString(sFaint.Render(fmt.Sprintf("  +%d do sistema (a mostra)", n)))
	}
	return b.String()
}

func levelStyle(l kube.Level) lipgloss.Style {
	switch l {
	case kube.LevelOK:
		return sOk
	case kube.LevelWarn:
		return sAcc
	case kube.LevelErr:
		return sErr
	}
	return sFg
}

// tableWidths: cada coluna do tamanho do maior valor (até 48); se não couber,
// encolhe a mais larga até caber. A coluna protect (o status, que diz o que
// está errado) só encolhe por último.
func tableWidths(cols []string, rows []kube.Row, w, protect int) []int {
	ws := make([]int, len(cols))
	for i, c := range cols {
		ws[i] = runewidth.StringWidth(c)
	}
	for _, r := range rows {
		for i, c := range r.Cells {
			if i < len(ws) {
				ws[i] = max(ws[i], min(48, runewidth.StringWidth(c)))
			}
		}
	}
	total := func() int {
		t := 1
		for _, x := range ws {
			t += x + 2
		}
		return t
	}
	for total() > w {
		big := -1
		for i := range ws {
			if i != protect && ws[i] > 8 && (big < 0 || ws[i] > ws[big]) {
				big = i
			}
		}
		if big < 0 { // as outras já estão no mínimo: aí encolhe qualquer uma
			for i := range ws {
				if ws[i] > 4 && (big < 0 || ws[i] > ws[big]) {
					big = i
				}
			}
		}
		if big < 0 {
			break
		}
		ws[big]--
	}
	return ws
}

func (m Model) viewKubeTable(v *kubeView, w, h int) []string {
	ready := v.tableView == v.view && !v.tableAt.IsZero()
	t := v.table
	t.Rows = v.rows()
	head := m.kubeBar(v, len(t.Rows), ready)
	if !ready {
		return []string{head, sFaint.Render(" carregando…")}
	}
	out := []string{head}
	if len(t.Rows) == 0 {
		if v.filter != "" {
			return append(out, sFaint.Render(" nada com \""+v.filter+"\" (esc limpa a busca)"))
		}
		return append(out, sFaint.Render(" nada aqui"))
	}
	// com um namespace escolhido, a coluna NAMESPACE só repete o mesmo nome
	var keep []int
	for i, c := range t.Columns {
		if c == "NAMESPACE" && (v.tableNS != "" || allEmpty(t.Rows, i)) {
			continue
		}
		keep = append(keep, i)
	}
	cols := make([]string, len(keep))
	rows := make([]kube.Row, len(t.Rows))
	for j, i := range keep {
		cols[j] = t.Columns[i]
	}
	statusCol := -1
	for j, i := range keep {
		if i == t.StatusCol {
			statusCol = j
		}
	}
	for r, row := range t.Rows {
		cells := make([]string, len(keep))
		for j, i := range keep {
			if i < len(row.Cells) {
				cells[j] = row.Cells[i]
			}
		}
		row.Cells = cells
		rows[r] = row
	}
	ws := tableWidths(cols, rows, w, statusCol)
	col := func(s string, n int) string { return runewidth.FillRight(runewidth.Truncate(s, n, "…"), n) }
	hdr := " "
	for i, c := range cols {
		hdr += col(c, ws[i]) + "  "
	}
	out = append(out, sBold.Render(strings.TrimRight(hdr, " ")))
	n := h - 2
	for i := v.tOff; i < min(len(rows), v.tOff+n); i++ {
		r := rows[i]
		selected := i == v.tSel
		cell := func(st lipgloss.Style, s string) string {
			if selected {
				st = st.Background(cSel)
				if v.focus == 1 {
					st = st.Bold(true)
				}
			}
			return st.Render(s)
		}
		line := cell(sFg, " ")
		for j, c := range r.Cells {
			st := sDim
			switch {
			case j == statusCol:
				st = levelStyle(r.Level)
			case cols[j] == "NOME" || cols[j] == "OBJETO":
				st = sFg
				if selected && v.focus == 1 {
					st = sAcc
				}
			}
			line += cell(st, col(c, ws[j]))
			if j < len(r.Cells)-1 {
				line += cell(sFg, "  ")
			}
		}
		out = append(out, zone.Mark(fmt.Sprintf("krow:%d", i), line))
	}
	return out
}

func allEmpty(rows []kube.Row, col int) bool {
	for _, r := range rows {
		if col < len(r.Cells) && r.Cells[col] != "" {
			return false
		}
	}
	return true
}

// ---- RBAC: o que a conta pode fazer ----

func kubeCanI(v *kubeView, r kube.Row) tea.Cmd {
	who := r.Cells[3]
	v.say("perguntando ao cluster o que "+who+" pode fazer…", false)
	kctx := v.kctx.Name
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		text, err := kube.CanI(ctx, kctx, r.SubjectNS, r.Subject, r.SubjectGroup)
		where := ""
		if r.SubjectNS != "" {
			where = " (no namespace " + r.SubjectNS + ")"
		}
		return kubeDescribeMsg{v: v, title: "o que " + who + " pode fazer" + where, text: text, err: err}
	}
}

// ---- ações em deployments (confirmam antes: mudam o cluster) ----

type kubeActionMsg struct {
	v   *kubeView
	out string
	err error
}

func kubeAction(v *kubeView, what string, f func(ctx context.Context) (string, error)) tea.Cmd {
	v.say(what+"…", false)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		out, err := f(ctx)
		return kubeActionMsg{v, out, err}
	}
}

func (m *Model) onKubeAction(msg kubeActionMsg) tea.Cmd {
	v := msg.v
	if v.closed {
		return nil
	}
	if msg.err != nil {
		v.say(msg.err.Error(), true)
		return nil
	}
	v.say("✓ "+msg.out, false)
	return m.kubeLoad(v)
}

func (m *Model) askKubeRestart(v *kubeView, r kube.Row) {
	kctx := v.kctx.Name
	m.modal = &confirmModal{
		title: "Reiniciar deployment", okLabel: "Reiniciar", focusOK: false,
		text: "Reiniciar " + r.Name + " (ns " + r.Namespace + ") no cluster " + kctx + "?\n\n" +
			"Os pods são trocados por novos, um a um (rollout restart). Com 1 réplica só, " +
			"o serviço pode ficar fora uns segundos.",
		onOK: func(m *Model) tea.Cmd {
			return kubeAction(v, "reiniciando "+r.Name, func(ctx context.Context) (string, error) {
				return kube.Restart(ctx, kctx, r.Namespace, "deployment", r.Name)
			})
		},
	}
}

// kubeScaleModal pergunta quantas réplicas.
type kubeScaleModal struct {
	v   *kubeView
	r   kube.Row
	cur int
	in  textinput.Model
	err string
}

func newKubeScaleModal(v *kubeView, r kube.Row) *kubeScaleModal {
	cur := 0
	for i, c := range v.table.Columns {
		if c == "PRONTOS" && i < len(r.Cells) {
			_, want, _ := strings.Cut(r.Cells[i], "/")
			cur, _ = strconv.Atoi(want)
		}
	}
	sm := &kubeScaleModal{v: v, r: r, cur: cur, in: newInput("", 8)}
	sm.in.SetValue(strconv.Itoa(cur))
	sm.in.CharLimit = 4
	sm.in.Focus()
	sm.in.CursorEnd()
	return sm
}

func (sm *kubeScaleModal) submit(m *Model) (tea.Cmd, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(sm.in.Value()))
	if err != nil || n < 0 || n > 500 {
		sm.err = "digite um número de 0 a 500"
		return nil, false
	}
	if n == sm.cur {
		return nil, true
	}
	v, r, kctx := sm.v, sm.r, sm.v.kctx.Name
	return kubeAction(v, fmt.Sprintf("escalando %s pra %d", r.Name, n), func(ctx context.Context) (string, error) {
		return kube.Scale(ctx, kctx, r.Namespace, "deployment", r.Name, n)
	}), true
}

func (sm *kubeScaleModal) update(m *Model, msg tea.Msg) (tea.Cmd, bool) {
	if mm, ok := isLeftClick(msg); ok {
		switch {
		case clicked("m:ok", mm):
			return sm.submit(m)
		case clicked("m:cancel", mm), clicked("m:close", mm):
			return nil, true
		}
		return nil, false
	}
	if k, ok := msg.(tea.KeyMsg); ok {
		sm.err = ""
		switch k.String() {
		case "esc":
			return nil, true
		case "enter":
			return sm.submit(m)
		case "up", "+":
			n, _ := strconv.Atoi(sm.in.Value())
			sm.in.SetValue(strconv.Itoa(n + 1))
			sm.in.CursorEnd()
			return nil, false
		case "down", "-":
			n, _ := strconv.Atoi(sm.in.Value())
			sm.in.SetValue(strconv.Itoa(max(0, n-1)))
			sm.in.CursorEnd()
			return nil, false
		}
	}
	var cmd tea.Cmd
	sm.in, cmd = sm.in.Update(msg)
	return cmd, false
}

func (sm *kubeScaleModal) view(m *Model) string {
	rows := []string{
		sDim.Render(fmt.Sprintf("  %s (ns %s) · hoje: %d", sm.r.Name, sm.r.Namespace, sm.cur)),
		"",
		fieldRow("Réplicas", true, fieldBox(sm.in.View(), 8)),
		"",
	}
	if sm.err != "" {
		rows = append(rows, sErr.Render("  "+sm.err))
	} else {
		rows = append(rows, sFaint.Render("  ↑↓ muda · 0 para tudo · enter aplica no cluster"))
	}
	btns := button("m:cancel", " Cancelar ", false, false) + "  " + button("m:ok", " Aplicar ", true, true)
	rows = append(rows, "", lipgloss.PlaceHorizontal(50, lipgloss.Right, btns), "")
	return dialog("Escalar deployment", 56, strings.Join(rows, "\n"))
}
