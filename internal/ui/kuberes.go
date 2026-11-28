package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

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
}

type kubeTableMsg struct {
	v     *kubeView
	view  int
	ns    string
	table kube.Table
	err   error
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
		t, err := load(ctx, kctx, ns)
		return kubeTableMsg{v, view, ns, t, err}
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
	if v.tableView == msg.view && v.tSel < len(v.table.Rows) {
		cur = rowKey(v.table.Rows[v.tSel])
	}
	if v.tableView != msg.view {
		v.tSel, v.tOff = 0, 0
	}
	v.table, v.tableView, v.tableNS, v.tableAt = msg.table, msg.view, msg.ns, time.Now()
	v.tSel = min(v.tSel, max(0, len(v.table.Rows)-1))
	for i, r := range v.table.Rows {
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
	if v.view == kvPods || v.focus != 1 || v.tableView != v.view || v.tSel >= len(v.table.Rows) {
		return ""
	}
	r := v.table.Rows[v.tSel]
	if r.Level < kube.LevelWarn {
		return ""
	}
	return r.Note
}

func (m *Model) kubeTableKey(v *kubeView, key string) tea.Cmd {
	rows := v.table.Rows
	if v.tableView != v.view {
		rows = nil // ainda carregando a vista nova
	}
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
	case "left", "h":
		v.focus = 0
		return nil
	}
	v.tSel = max(0, min(len(rows)-1, v.tSel))
	v.tOff = scrollInto(v.tSel, v.tOff, n)
	if v.tSel >= len(rows) {
		return nil
	}
	r := rows[v.tSel]
	switch key {
	case "enter":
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
	head := m.kubeBar(v, len(t.Rows), ready)
	if !ready {
		return []string{head, sFaint.Render(" carregando…")}
	}
	out := []string{head}
	if len(t.Rows) == 0 {
		return append(out, sFaint.Render(" nada aqui"))
	}
	// com um namespace escolhido, a coluna NAMESPACE só repete o mesmo nome
	var keep []int
	for i, c := range t.Columns {
		if c == "NAMESPACE" && v.tableNS != "" {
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
