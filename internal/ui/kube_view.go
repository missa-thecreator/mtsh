package ui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"
	"github.com/mattn/go-runewidth"

	"mtsh/internal/config"
	"mtsh/internal/kube"
	"mtsh/internal/session"
)

// Desenho e mouse da parte de Kubernetes: cards dos clusters (área
// principal) e a visualização do cluster (namespaces à esquerda, listas à
// direita).

func (m Model) viewKubeMain() string {
	w := m.mainW()
	cards := m.kubeCards()
	title := m.sectionHeading(config.SecKube) + sDim.Render("   "+plural(len(cards), "cluster", "clusters"))
	header := m.headerLine(title, "", w)
	var grid string
	switch {
	case !m.kubeLoaded:
		grid = sDim.Render("lendo o kubeconfig…")
	case m.kubeErr == errNoKubectl.Error():
		grid = lipgloss.NewStyle().Width(min(w, 70)).Render(
			sBold.Render("kubectl não encontrado.") + "\n\n" +
				sDim.Render("O mtsh usa o kubectl da sua máquina pra falar com os clusters (como usa o ssh pros servidores). ") +
				sDim.Render("Instale o kubectl e configure o acesso; os clusters aparecem aqui sozinhos."))
	case m.kubeErr != "":
		grid = sErr.Render("não deu pra ler o kubeconfig: " + m.kubeErr)
	case len(cards) == 0 && len(m.kubeCtxs) > 0:
		grid = sDim.Render("Nenhum cluster nesta pasta. Pra pôr um aqui, selecione o cluster e aperte e (escolhe a pasta).")
	case len(m.kubeCtxs) == 0:
		grid = lipgloss.NewStyle().Width(min(w, 70)).Render(
			sBold.Render("Nenhum cluster no kubeconfig.") + "\n\n" +
				sDim.Render("Os clusters vêm do mesmo lugar que o kubectl usa (~/.kube/config ou $KUBECONFIG). ") +
				sDim.Render("Configure o acesso no kubectl e eles aparecem aqui."))
	default:
		cols, cw := m.cols(), m.cardW()
		var lines []string
		first := m.gridOff * cols
		last := min(len(cards), first+m.gridRows()*cols)
		for start := first; start < last; start += cols {
			var row []string
			for i := start; i < min(start+cols, last); i++ {
				if i > start {
					row = append(row, " ")
				}
				row = append(row, zone.Mark(fmt.Sprintf("kubecard:%d", i), m.viewKubeCard(m.kubeCtxs[cards[i]], cw, i == m.cardSel)))
			}
			lines = append(lines, lipgloss.JoinHorizontal(lipgloss.Top, row...))
		}
		grid = strings.Join(lines, "\n") + "\n\n" +
			sFaint.Render("os clusters vêm do seu kubeconfig (o mesmo do kubectl) · e escolhe a pasta do cluster")
	}
	return lipgloss.NewStyle().PaddingLeft(2).Width(w + 2).Height(m.bodyH()).MaxHeight(m.bodyH()).
		Render(header + "\n\n" + grid)
}

func (m Model) viewKubeCard(c kube.Context, w int, sel bool) string {
	inner := w - 4
	focused := sel && m.focus == focusGrid
	nameStyle := sBold
	if focused {
		nameStyle = nameStyle.Foreground(cAcc)
	}
	name := nameStyle.Render(runewidth.Truncate(c.Name, inner, "…"))
	tag := ""
	switch {
	case m.kubeTabOpen(c.Name):
		tag = sOk.Render("● aberto")
	case c.Current:
		tag = sFaint.Render("atual")
	}
	if tag != "" {
		if gap := inner - lipgloss.Width(name) - lipgloss.Width(tag); gap > 0 {
			name += strings.Repeat(" ", gap) + tag
		}
	}
	server := strings.TrimPrefix(c.Server, "https://")
	if server == "" {
		server = c.Cluster
	}
	ns := c.Namespace
	if ns == "" {
		ns = "default"
	}
	who := sFaint.Render("ns ") + sDim.Render(runewidth.Truncate(ns, inner/2, "…")) +
		sFaint.Render(" · ") + sDim.Render(runewidth.Truncate(c.User, inner/2-6, "…"))
	connect := sBtnGhost.Render(btnConnect)
	if sel {
		connect = sBtnMain.Render(btnConnect)
	}
	var border lipgloss.TerminalColor = cLine
	if focused {
		border = cAcc
	} else if sel {
		border = cDim
	}
	return lipgloss.NewStyle().BorderStyle(lipgloss.NormalBorder()).BorderForeground(border).Padding(0, 1).Width(w - 2).
		Render(strings.Join([]string{name, sDim.Render(runewidth.Truncate(server, inner, "…")), who, connect}, "\n"))
}

// kubeGridKey trata o teclado nos cards de cluster.
func (m *Model) kubeGridKey(k string) tea.Cmd {
	cards := m.kubeCards()
	n, cols := len(cards), m.cols()
	switch k {
	case "right", "l":
		m.cardSel++
	case "left", "h":
		if m.cardSel%cols == 0 {
			m.focus = focusSide
		} else {
			m.cardSel--
		}
	case "down", "j":
		if m.cardSel+cols < n {
			m.cardSel += cols
		}
	case "up", "k":
		if m.cardSel-cols >= 0 {
			m.cardSel -= cols
		}
	case "enter":
		if m.cardSel < n {
			return m.openKube(m.kubeCtxs[cards[m.cardSel]])
		}
	case "r", "ctrl+r":
		return loadKubeContexts
	}
	return nil
}

func (m *Model) kubeCardClick(msg tea.MouseMsg) tea.Cmd {
	cards := m.kubeCards()
	for i := range cards {
		if !zone.Get(fmt.Sprintf("kubecard:%d", i)).InBounds(msg) {
			continue
		}
		m.focus = focusGrid
		m.cardSel = i
		_, y := zone.Get(fmt.Sprintf("kubecard:%d", i)).Pos(msg)
		id := fmt.Sprintf("kubecard:%d", i)
		if y == 4 || (m.lastClickID == id && time.Since(m.lastClickAt) < 400*time.Millisecond) {
			m.lastClickID = ""
			return m.openKube(m.kubeCtxs[cards[i]])
		}
		m.lastClickID, m.lastClickAt = id, time.Now()
		return nil
	}
	return nil
}

func (m *Model) kubeListW() int {
	cols, _ := m.termSize()
	return max(16, min(28, cols/5))
}

// kubeListH é quantas linhas a lista de namespaces mostra (tudo menos o título).
func (m *Model) kubeListH() int {
	_, rows := m.termSize()
	return max(1, rows-2-1)
}

// kubePodsH é quantas linhas de pods cabem (menos o título e o cabeçalho).
func (m *Model) kubePodsH() int {
	_, rows := m.termSize()
	return max(1, rows-2-2)
}

func (m Model) viewKubeTab(s *session.Session, v *kubeView) string {
	cols, rows := m.termSize()
	return lipgloss.NewStyle().PaddingLeft(1).Render(m.kubeHeader(v, cols) + "\n" + strings.Join(m.viewKube(v, cols, rows), "\n"))
}

func (m Model) kubeHeader(v *kubeView, cols int) string {
	toggle := kubeToggle(true)
	cols -= lipgloss.Width(toggle)
	bg := lipgloss.NewStyle().Background(cSel)
	parts := []string{
		bg.Foreground(cAcc).Bold(true).Render(" " + v.kctx.Name),
	}
	if s := strings.TrimPrefix(v.kctx.Server, "https://"); s != "" {
		parts = append(parts, bg.Foreground(cFg).Render(s))
	}
	ns := v.ns
	if ns == "" {
		ns = "todos os namespaces"
	} else {
		ns = "ns " + ns
	}
	parts = append(parts, bg.Foreground(cDim).Render(ns))
	line := strings.Join(parts, bg.Foreground(cFaint).Render("  ·  "))
	line = lipgloss.NewStyle().MaxWidth(cols).Render(line)
	if w := lipgloss.Width(line); w < cols {
		line += bg.Render(strings.Repeat(" ", cols-w))
	}
	return line + toggle
}

func (m Model) viewKube(v *kubeView, cols, rows int) []string {
	listW := m.kubeListW()
	rightW := cols - listW - 1
	top := rows - 2
	left := m.viewKubeNS(v, listW, top)
	right := m.viewKubePods(v, rightW, top)
	if v.view != kvPods {
		right = m.viewKubeTable(v, rightW, top)
	}
	sep := sFaint.Render("│")
	out := make([]string, 0, rows)
	for i := 0; i < top; i++ {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		out = append(out, lipgloss.NewStyle().Width(listW).MaxWidth(listW).Render(l)+sep+lipgloss.NewStyle().MaxWidth(rightW).Render(r))
	}
	status := sDim.Render(" " + v.msg)
	if v.msgErr {
		status = sErr.Render(" " + v.msg)
	}
	if note := v.note(); v.msg == "" && note != "" {
		status = sAcc.Render(" ! " + note) // por que a linha selecionada está vermelha/âmbar
	}
	out = append(out, lipgloss.NewStyle().MaxWidth(cols).Render(status))
	help := " ←→ troca a lista · / busca · tab namespaces · enter ações do pod · s shell · L logs · p logs anteriores · f port-forward · d describe · v yaml · x apaga · r atualiza · alt+v terminal"
	switch v.view {
	case kvDeployments:
		help = " ←→ troca a lista · / busca · tab namespaces · enter pods · L logs de todos · R reinicia · S escala · d describe · v yaml · e edita · r atualiza · alt+v terminal"
	case kvServices:
		help = " ←→ troca a lista · / busca · tab namespaces · enter mostra os pods · f port-forward · d describe · v yaml · e edita · y copia o nome · r atualiza · alt+v terminal"
	case kvRBAC:
		help = " ←→ troca a lista · / busca · tab namespaces · enter o que a conta pode fazer · a mostra/esconde as do sistema · d describe · v yaml · alt+v terminal"
	case kvNodes:
		help = " ←→ troca a lista · / busca · tab namespaces · d describe · v yaml · y copia o nome · r atualiza · alt+v terminal  (nós são do cluster todo)"
	default:
		if v.view != kvPods {
			help = " ←→ troca a lista · / busca · tab namespaces · d describe · v yaml · e edita · y copia o nome · r atualiza · alt+v terminal"
		}
	}
	out = append(out, sFaint.MaxWidth(cols).Render(help))
	return out
}

func (m Model) viewKubeNS(v *kubeView, w, h int) []string {
	title := lipgloss.NewStyle().Foreground(cDim).Bold(true)
	if v.focus == 0 {
		title = lipgloss.NewStyle().Background(cAcc).Foreground(cDark).Bold(true)
	}
	out := []string{title.Render(" Namespaces ")}
	if !v.nsLoaded {
		return append(out, sFaint.Render(" carregando…"))
	}
	rows := v.nsRows()
	n := h - 1
	for i := v.nsOff; i < min(len(rows), v.nsOff+n); i++ {
		label := rows[i]
		if label == "" {
			label = "* todos"
		}
		text := runewidth.FillRight(" "+runewidth.Truncate(label, w-2, "…"), w)
		st := sFg
		switch {
		case i == v.nsSel && v.focus == 0:
			st = sRowSelFocus
		case i == v.nsSel:
			st = sRowSel
		case rows[i] == "":
			st = sDim
		}
		out = append(out, zone.Mark(fmt.Sprintf("kns:%d", i), st.Render(text)))
	}
	return out
}

// kubeStatusStyle pinta o status: verde se está bem, âmbar se está subindo, vermelho se deu problema.
func kubeStatusStyle(p kube.Pod) lipgloss.Style {
	switch {
	case p.Status == "Completed":
		return sDim
	case p.Healthy():
		return sOk
	case p.Status == "Running", p.Status == "Pending", p.Status == "ContainerCreating",
		p.Status == "PodInitializing", p.Status == "Terminating", strings.HasPrefix(p.Status, "Init:"):
		return sAcc
	}
	return sErr
}

func (m Model) viewKubePods(v *kubeView, w, h int) []string {
	// desenha numa cópia com a lista já filtrada pela busca
	vv := *v
	vv.pods = v.shownPods()
	v = &vv
	head := m.kubeBar(v, len(v.pods), !v.podsAt.IsZero())
	if v.loading && v.podsAt.IsZero() {
		return []string{head, sFaint.Render(" carregando…")}
	}
	out := []string{head}
	if len(v.pods) == 0 {
		if !v.podsAt.IsZero() {
			msg := " nenhum pod aqui"
			if v.filter != "" {
				msg = " nenhum pod com \"" + v.filter + "\" (esc limpa a busca)"
			}
			out = append(out, sFaint.Render(msg))
		}
		return out
	}
	allNS := v.podsNS == ""
	// colunas fixas; o nome fica com o que sobrar
	nsW := 0
	if allNS {
		for _, p := range v.pods {
			nsW = max(nsW, runewidth.StringWidth(p.Namespace))
		}
		nsW = min(nsW, 18)
	}
	stW := 8
	for _, p := range v.pods {
		stW = max(stW, runewidth.StringWidth(p.Status))
	}
	stW = min(stW, 22)
	const readyW, restW, ageW = 7, 9, 6
	nodeW := 0
	for _, p := range v.pods {
		nodeW = max(nodeW, runewidth.StringWidth(p.Node))
	}
	nodeW = min(max(nodeW, 3), 16)
	fixed := readyW + stW + restW + ageW + 2*5
	if allNS {
		fixed += nsW + 2
	}
	nameW := w - 1 - fixed - nodeW - 2
	if nameW < 16 { // sem espaço: some a coluna do nó
		nameW += nodeW + 2
		nodeW = 0
	}
	nameW = max(8, nameW)
	col := func(s string, n int) string { return runewidth.FillRight(runewidth.Truncate(s, n, "…"), n) }
	hdr := " "
	if allNS {
		hdr += col("NAMESPACE", nsW) + "  "
	}
	hdr += col("NOME", nameW) + "  " + col("PRONTOS", readyW) + "  " + col("STATUS", stW) + "  " +
		col("REINÍCIOS", restW) + "  " + col("IDADE", ageW)
	if nodeW > 0 {
		hdr += "  " + col("NÓ", nodeW)
	}
	out = append(out, sBold.Render(hdr))
	now := time.Now()
	n := h - 2
	for i := v.off; i < min(len(v.pods), v.off+n); i++ {
		p := v.pods[i]
		selected := i == v.sel
		cell := func(st lipgloss.Style, s string) string {
			if selected {
				if v.focus == 1 {
					st = st.Background(cSel).Bold(true)
				} else {
					st = st.Background(cSel)
				}
			}
			return st.Render(s)
		}
		gap := cell(sFg, "  ")
		line := cell(sFg, " ")
		if allNS {
			line += cell(sDim, col(p.Namespace, nsW)) + gap
		}
		nameSt := sFg
		if selected && v.focus == 1 {
			nameSt = sAcc
		}
		restSt := sDim
		if p.Restarts > 0 {
			restSt = sAcc
		}
		line += cell(nameSt, col(p.Name, nameW)) + gap + cell(sDim, col(p.Ready, readyW)) + gap +
			cell(kubeStatusStyle(p), col(p.Status, stW)) + gap + cell(restSt, col(fmt.Sprint(p.Restarts), restW)) + gap +
			cell(sDim, col(kube.Age(p.Created, now), ageW))
		if nodeW > 0 {
			line += gap + cell(sDim, col(p.Node, nodeW))
		}
		out = append(out, zone.Mark(fmt.Sprintf("kpod:%d", i), line))
	}
	return out
}

func (m *Model) kubeMouse(v *kubeView, msg tea.MouseMsg) (tea.Cmd, bool) {
	cols, rows := m.termSize()
	x, y := msg.X-(m.sideW()+1), msg.Y-sessionOriginY
	if x < -1 || x >= cols || y < 0 || y >= rows {
		return nil, false
	}
	if msg.Action != tea.MouseActionPress {
		return nil, true
	}
	wheel := map[tea.MouseButton]int{tea.MouseButtonWheelUp: -3, tea.MouseButtonWheelDown: 3}
	if d, ok := wheel[msg.Button]; ok {
		if x < m.kubeListW() {
			v.nsOff = max(0, min(len(v.nsRows())-m.kubeListH(), v.nsOff+d))
		} else if v.view != kvPods {
			v.tOff = max(0, min(len(v.rows())-m.kubePodsH(), v.tOff+d))
			v.tSel = max(v.tOff, min(v.tSel, v.tOff+m.kubePodsH()-1))
		} else {
			v.off = max(0, min(len(v.shownPods())-m.kubePodsH(), v.off+d))
			v.sel = max(v.off, min(v.sel, v.off+m.kubePodsH()-1))
		}
		return nil, true
	}
	if msg.Button != tea.MouseButtonLeft {
		return nil, true
	}
	for i := range kubeViews {
		if zone.Get(fmt.Sprintf("kview:%d", i)).InBounds(msg) {
			v.focus = 1
			return m.kubeSetView(v, i), true
		}
	}
	if v.view != kvPods {
		for i := v.tOff; i < min(len(v.rows()), v.tOff+m.kubePodsH()); i++ {
			if zone.Get(fmt.Sprintf("krow:%d", i)).InBounds(msg) {
				again := v.focus == 1 && v.tSel == i && time.Since(v.lastClick) < 500*time.Millisecond
				v.focus, v.tSel, v.lastClick = 1, i, time.Now()
				if again {
					v.lastClick = time.Time{}
					return m.kubeTableKey(v, "enter"), true
				}
				return nil, true
			}
		}
	}
	rowsNS := v.nsRows()
	for i := v.nsOff; i < min(len(rowsNS), v.nsOff+m.kubeListH()); i++ {
		if zone.Get(fmt.Sprintf("kns:%d", i)).InBounds(msg) {
			v.focus, v.nsSel = 0, i
			return m.kubeSetNS(v, rowsNS[i]), true
		}
	}
	for i := v.off; v.view == kvPods && i < min(len(v.shownPods()), v.off+m.kubePodsH()); i++ {
		if zone.Get(fmt.Sprintf("kpod:%d", i)).InBounds(msg) {
			again := v.focus == 1 && v.sel == i && time.Since(v.lastClick) < 500*time.Millisecond
			v.focus, v.sel, v.lastClick = 1, i, time.Now()
			if again { // dois cliques: as ações do pod
				v.lastClick = time.Time{}
				m.modal = newKubePodMenu(v, v.shownPods()[i])
			}
			return nil, true
		}
	}
	return nil, true
}
