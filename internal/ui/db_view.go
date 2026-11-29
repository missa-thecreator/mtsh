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
	"mtsh/internal/dbconn"
)

// Desenho e mouse dos bancos: cards (área principal) e a aba do banco
// (lista, editor e resultado).

func (m *Model) dbMouse(v *dbView, msg tea.MouseMsg) (tea.Cmd, bool) {
	cols, rows := m.termSize()
	x, y := msg.X-(m.sideW()+1), msg.Y-sessionOriginY
	// arrastar a borda entre a lista e o editor muda a largura da lista
	// (x conta a partir do começo da lista, então a borda fica em x == listW)
	listW, _ := m.dbLayout()
	switch {
	case m.dbResizing && msg.Action == tea.MouseActionMotion:
		m.cfg.DBListWidth = dbClampListW(x, cols)
		return nil, true
	case m.dbResizing && msg.Action == tea.MouseActionRelease:
		m.dbResizing = false
		m.persist()
		return nil, true
	case msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft &&
		x == listW && y >= 0 && y < rows-2:
		m.dbResizing = true
		m.cfg.DBListWidth = listW
		return nil, true
	}
	if x < -1 || x >= cols || y < 0 || y >= rows {
		return nil, false
	}
	if v.edDrag && msg.Action != tea.MouseActionPress {
		// arrastando no editor: estende a seleção até onde o mouse está
		if msg.Action == tea.MouseActionMotion {
			if ex, ey := zone.Get("db:editor").Pos(msg); ex >= 0 && ey >= 0 {
				v.editor.Click(ex, ey, true)
			}
		}
		if msg.Action == tea.MouseActionRelease {
			v.edDrag = false
		}
		return nil, true
	}
	if msg.Action != tea.MouseActionPress {
		return nil, true
	}
	wheel := map[tea.MouseButton]int{tea.MouseButtonWheelUp: -3, tea.MouseButtonWheelDown: 3}
	if d, ok := wheel[msg.Button]; ok {
		switch {
		case zone.Get("db:list").InBounds(msg):
			v.off = max(0, min(len(dbRows(v))-m.dbListH(), v.off+d))
		case zone.Get("db:editor").InBounds(msg):
			_, edH := m.dbLayout()
			v.editor.Scroll(d, edH-1)
		case zone.Get("db:grid").InBounds(msg) && v.res != nil:
			v.rOff = max(0, min(len(v.res.Rows)-m.dbGridH(), v.rOff+d))
			v.rRow = max(v.rOff, min(v.rRow, v.rOff+m.dbGridH()-1))
		}
		return nil, true
	}
	if msg.Button != tea.MouseButtonLeft {
		return nil, true
	}
	for i := v.off; i < v.off+m.dbListH(); i++ {
		if zone.Get(fmt.Sprintf("db:l:%d", i)).InBounds(msg) {
			again := v.sel == i && v.focus == 0
			v.sel = i
			v.setFocus(0)
			if again { // segundo clique abre
				return m.dbOpenRow(v), true
			}
			return nil, true
		}
	}
	if v.res != nil {
		for i := v.rOff; i < min(len(v.res.Rows), v.rOff+m.dbGridH()); i++ {
			if z := zone.Get(fmt.Sprintf("db:r:%d", i)); z.InBounds(msg) {
				col := v.rCol
				px, _ := z.Pos(msg)
				for _, sp := range v.colSpans {
					if px >= sp.x0 && px < sp.x1 {
						col = sp.col
					}
				}
				// segundo clique na mesma célula, ou dois rápidos na linha (a grade
				// pode ter rolado pra mostrar a célula inteira), mostra o valor inteiro
				quick := time.Since(v.lastClick) < 500*time.Millisecond
				if v.focus == 2 && v.rRow == i && (v.rCol == col || quick) {
					v.lastClick = time.Time{}
					return m.dbResultKey(v, "enter"), true
				}
				v.rRow, v.rCol, v.lastClick = i, col, time.Now()
				v.setFocus(2)
				return nil, true
			}
		}
	}
	if zone.Get("db:editor").InBounds(msg) {
		v.setFocus(1)
		ex, ey := zone.Get("db:editor").Pos(msg)
		v.editor.Click(ex, ey, msg.Shift)
		v.edDrag = true
	}
	return nil, true
}

func (m Model) viewDBMain() string {
	w := m.mainW()
	cards := m.dbCards()
	title := m.sectionHeading(config.SecDB) + sDim.Render("   "+plural(len(cards), "banco", "bancos"))
	header := m.headerLine(title, zone.Mark("act:newdb", sBtnMain.Render(" + Banco ")), w)
	var grid string
	switch {
	case len(cards) == 0 && len(m.cfg.Databases) > 0:
		grid = sDim.Render("Nenhum banco nesta pasta. ") + sAcc.Render("+ Banco") + sDim.Render(" (ou a) cria um aqui; ") +
			sDim.Render("pra mover um banco pra cá, edite ele (e) e escolha a Pasta.")
	case len(cards) == 0:
		grid = lipgloss.NewStyle().Width(min(w, 70)).Render(
			sBold.Render("Nenhum banco ainda.") + "\n\n" +
				sDim.Render("Cadastre um em ") + sAcc.Render("+ Banco") + sDim.Render(" (ou a). Dá pra chegar nele por um servidor já cadastrado ") +
				sDim.Render("(túnel SSH, sem abrir porta) ou direto, se o seu computador já alcança o banco.") + "\n\n" +
				sDim.Render("MySQL, MariaDB e PostgreSQL."))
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
				row = append(row, zone.Mark(fmt.Sprintf("dbcard:%d", i), m.viewDBCard(m.cfg.Databases[cards[i]], cw, i == m.cardSel)))
			}
			lines = append(lines, lipgloss.JoinHorizontal(lipgloss.Top, row...))
		}
		grid = strings.Join(lines, "\n")
	}
	return lipgloss.NewStyle().PaddingLeft(2).Width(w + 2).Height(m.bodyH()).MaxHeight(m.bodyH()).
		Render(header + "\n\n" + grid)
}

func (m Model) viewDBCard(d config.Database, w int, sel bool) string {
	inner := w - 4
	focused := sel && m.focus == focusGrid
	nameStyle := sBold
	if focused {
		nameStyle = nameStyle.Foreground(cAcc)
	}
	name := nameStyle.Render(runewidth.Truncate(d.Name, inner, "…"))
	if m.dbTabOpen(d.Name) {
		if gap := inner - lipgloss.Width(name) - lipgloss.Width("● aberto"); gap > 0 {
			name += strings.Repeat(" ", gap) + sOk.Render("● aberto")
		}
	}
	host := d.Host
	if host == "" {
		host = "127.0.0.1"
	}
	if d.Port != 0 {
		host += fmt.Sprintf(":%d", d.Port)
	}
	who := engineShort(d.Engine) + " · " + d.User + "@" + host
	if d.DB != "" {
		who += "/" + d.DB
	}
	via := sFaint.Render("direto")
	if d.Via != "" {
		via = sDim.Render(runewidth.Truncate(viaShort(d.Via), inner, "…"))
	}
	connect := sBtnGhost.Render(btnConnect)
	if sel {
		connect = sBtnMain.Render(btnConnect)
	}
	buttons := connect + " " + sBtnGhost.Foreground(cDim).Render(btnEdit)
	var border lipgloss.TerminalColor = cLine
	if focused {
		border = cAcc
	} else if sel {
		border = cDim
	}
	return lipgloss.NewStyle().BorderStyle(lipgloss.NormalBorder()).BorderForeground(border).Padding(0, 1).Width(w - 2).
		Render(strings.Join([]string{name, sDim.Render(runewidth.Truncate(who, inner, "…")), via, buttons}, "\n"))
}

// dbGridKey trata o teclado nos cards de banco.
func (m *Model) dbGridKey(k string) tea.Cmd {
	cards := m.dbCards()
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
			return m.openDB(m.cfg.Databases[cards[m.cardSel]])
		}
	}
	return nil
}

func (m *Model) dbLayout() (listW, edH int) {
	cols, rows := m.termSize()
	listW = max(18, min(32, cols/4))
	if w := m.cfg.DBListWidth; w > 0 { // escolhida arrastando a borda
		listW = dbClampListW(w, cols)
	}
	return listW, max(3, min(12, (rows-2)/3))
}

// dbClampListW: a lista tem um mínimo, e o editor/resultado ficam com pelo menos 40 colunas.
func dbClampListW(w, cols int) int { return max(12, min(w, cols-1-40)) }

// dbListH é quantas linhas a lista mostra (tudo menos o título).
func (m *Model) dbListH() int {
	_, rows := m.termSize()
	return max(1, rows-2-1)
}

// dbGridH é quantas linhas de dados cabem na grade.
func (m *Model) dbGridH() int {
	_, rows := m.termSize()
	_, edH := m.dbLayout()
	return max(1, rows-2-edH-2-1) // status+ajuda, editor, linha do resultado, cabeçalho das colunas
}

func (m Model) viewDBTab(v *dbView) string {
	cols, rows := m.termSize()
	return lipgloss.NewStyle().PaddingLeft(1).Render(m.dbHeader(v, cols) + "\n" + strings.Join(m.viewDB(v, cols, rows), "\n"))
}

// dbHeader é a barra de título da aba: banco, tipo, base e por onde passa.
func (m Model) dbHeader(v *dbView, cols int) string {
	bg := lipgloss.NewStyle().Background(cSel)
	d := v.cfg
	parts := []string{
		bg.Foreground(cAcc).Bold(true).Render(" " + d.Name),
		bg.Foreground(cFg).Render(engineLabel(d.Engine)),
	}
	if d.Via != "" {
		parts = append(parts, bg.Foreground(cDim).Render(viaShort(d.Via)))
	} else {
		parts = append(parts, bg.Foreground(cDim).Render("direto"))
	}
	if v.conn != nil && (v.conn.listDBs || (v.cfg.Engine == dbconn.MySQL && v.conn.current == "")) {
		// ainda escolhendo (no Postgres a conexão já está numa base, mas não é a escolhida)
		parts = append(parts, bg.Foreground(cAcc).Render("escolha uma base"))
	} else if v.conn != nil && v.conn.current != "" {
		parts = append(parts, bg.Foreground(cFg).Render("base "+v.conn.current))
	}
	if v.conn == nil && !v.connecting {
		parts = append(parts, bg.Foreground(cErr).Render("desconectado"))
	}
	line := strings.Join(parts, bg.Foreground(cFaint).Render("  ·  "))
	line = lipgloss.NewStyle().MaxWidth(cols).Render(line)
	if w := lipgloss.Width(line); w < cols {
		line += bg.Render(strings.Repeat(" ", cols-w))
	}
	return line
}

func (m Model) viewDB(v *dbView, cols, rows int) []string {
	listW, edH := m.dbLayout()
	rightW := cols - listW - 1
	top := rows - 2
	left := m.viewDBList(v, listW, top)

	var right []string
	switch {
	case v.connecting:
		right = []string{"", sDim.Render("  conectando…")}
	case v.conn == nil:
		right = []string{"", sDim.Render("  sem conexão · r ou enter tenta de novo · x fecha a aba")}
	default:
		edTitle := lipgloss.NewStyle().Foreground(cDim).Bold(true)
		if v.focus == 1 {
			edTitle = lipgloss.NewStyle().Background(cAcc).Foreground(cDark).Bold(true)
		}
		hint := "  F5 roda o comando onde está o cursor · shift+setas selecionam"
		if v.editor.HasSelection() {
			hint = "  F5 roda a seleção · ctrl+c copia · esc desfaz"
		}
		right = append(right, edTitle.Render(" Editor SQL ")+sFaint.Render(hint))
		// a primeira linha é o título
		ed := v.editor.View(rightW, max(1, edH-1))
		right = append(right, strings.Split(zone.Mark("db:editor", strings.Join(ed, "\n")), "\n")...)
		for len(right) < edH {
			right = append(right, "")
		}
		right = append(right, m.viewDBResults(v, rightW, top-edH)...)
	}
	sep := sFaint.Render("│")
	if m.dbResizing {
		sep = sAcc.Render("│")
	}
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
	if v.exporting != nil {
		status = sAcc.Render(fmt.Sprintf(" exportando… %s ", plural(int(v.exporting.Load()), "linha", "linhas"))) +
			sFaint.Render("ctrl+c cancela · "+v.runText)
	} else if v.running != nil {
		status = sAcc.Render(" rodando… ") + sFaint.Render("ctrl+c cancela · "+oneLine(v.runText))
	} else if v.connecting {
		status = sAcc.Render(" conectando em " + v.cfg.Name + "…")
	}
	out = append(out, lipgloss.NewStyle().MaxWidth(cols).Render(status))
	help := " F5 roda o comando do cursor (ou a seleção) · tab troca · enter (ou 2 cliques) abre a tabela ou vê o valor inteiro · y copia · e exporta · esc volta"
	out = append(out, sFaint.MaxWidth(cols).Render(help))
	return out
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func (m Model) viewDBList(v *dbView, w, h int) []string {
	title := " Tabelas"
	if v.conn != nil && (v.conn.listDBs || (v.cfg.Engine == dbconn.MySQL && v.conn.current == "")) {
		title = " Bases"
	}
	st := lipgloss.NewStyle().Foreground(cDim).Bold(true)
	if v.focus == 0 {
		st = lipgloss.NewStyle().Background(cAcc).Foreground(cDark).Bold(true)
	}
	lines := []string{st.MaxWidth(w).Render(title)}
	rows := dbRows(v)
	var body []string
	for i := v.off; i < min(len(rows), v.off+h-1); i++ {
		r := rows[i]
		ls := sFg
		switch {
		case r.faint:
			ls = sDim
		case r.accent:
			ls = sAcc
		}
		line := ls.Render(" " + r.label)
		if i == v.sel {
			hl := lipgloss.NewStyle().Background(cSel).Foreground(cFg)
			if v.focus == 0 {
				hl = hl.Foreground(cAcc).Bold(true)
			}
			line = hl.Width(w).MaxWidth(w).Render(" " + r.label)
		}
		body = append(body, zone.Mark(fmt.Sprintf("db:l:%d", i), lipgloss.NewStyle().MaxWidth(w).Render(line)))
	}
	for len(body) < h-1 {
		body = append(body, "")
	}
	marked := strings.Split(zone.Mark("db:list", strings.Join(body, "\n")), "\n")
	return append(lines, marked...)
}

func (m Model) viewDBResults(v *dbView, w, h int) []string {
	head := lipgloss.NewStyle().Foreground(cDim).Bold(true)
	if v.focus == 2 {
		head = lipgloss.NewStyle().Background(cAcc).Foreground(cDark).Bold(true)
	}
	r := v.res
	if r == nil {
		return []string{head.Render(" Resultado "), sFaint.Render(" nada ainda: escreva um comando e aperte F5")}
	}
	if !r.IsQuery || len(r.Columns) == 0 {
		return []string{head.Render(" Resultado "), sOk.Render(" ✓ " + plural(int(r.Affected), "linha afetada", "linhas afetadas"))}
	}
	info := fmt.Sprintf(" Resultado · %s × %s ", plural(len(r.Rows), "linha", "linhas"), plural(len(r.Columns), "coluna", "colunas"))
	out := []string{head.Render(info)}

	// largura de cada coluna: o maior entre o nome e os valores (amostra), até 40
	widths := make([]int, len(r.Columns))
	for c, name := range r.Columns {
		widths[c] = max(4, lipgloss.Width(name))
		for i := 0; i < min(len(r.Rows), 300); i++ {
			widths[c] = max(widths[c], lipgloss.Width(cellText(r.Rows[i][c].Text)))
		}
		widths[c] = min(widths[c], 40)
	}
	// espaço das setas: ‹ à esquerda (rolou) e › à direita (tem mais)
	const lead, tail = 1, 2
	room := w - lead - tail
	// garante a coluna destacada inteira à vista, andando cOff pra direita se preciso
	fits := func(from, to int) bool {
		used := 0
		for c := from; c <= to; c++ {
			used += widths[c] + 3
		}
		return used <= room
	}
	for v.cOff < v.rCol && !fits(v.cOff, v.rCol) {
		v.cOff++
	}
	var visible []int
	used := 0
	for c := v.cOff; c < len(r.Columns) && used+widths[c]+3 <= room; c++ {
		visible = append(visible, c)
		used += widths[c] + 3
	}
	if len(visible) == 0 && v.cOff < len(r.Columns) {
		visible = []int{v.cOff}
		widths[v.cOff] = max(1, room-3)
		used = room
	}
	// a próxima coluna não cabe inteira: aparece cortada no que sobrou, em vez
	// de deixar o espaço vazio (fica inteira quando a seleção chega nela)
	if next := v.cOff + len(visible); next < len(r.Columns) && room-used >= 3+4 {
		widths[next] = room - used - 3
		visible = append(visible, next)
	}
	cell := func(text string, wd int) string {
		text = runewidth.Truncate(cellText(text), wd, "…")
		return " " + text + strings.Repeat(" ", max(0, wd-lipgloss.Width(text))) + " "
	}
	// a coluna da esquerda é sempre reservada: com ou sem ‹, cabeçalho e linhas alinham
	left := " "
	if v.cOff > 0 {
		left = "‹"
	}
	hdr := sAcc.Render(left)
	v.colSpans = v.colSpans[:0]
	x := lipgloss.Width(left)
	for _, c := range visible {
		v.colSpans = append(v.colSpans, colSpan{c, x, x + widths[c] + 3})
		x += widths[c] + 3
	}
	for _, c := range visible {
		hdr += sBold.Render(cell(r.Columns[c], widths[c])) + sFaint.Render("│")
	}
	if len(visible) > 0 && visible[len(visible)-1] < len(r.Columns)-1 {
		hdr += sAcc.Render(" ›") // tem mais colunas à direita (→ anda)
	}
	out = append(out, hdr)
	if len(r.Rows) == 0 {
		return append(out, sFaint.Render(" (nenhuma linha)"))
	}
	n := h - 2
	var body []string
	for i := v.rOff; i < min(len(r.Rows), v.rOff+n); i++ {
		line := " "
		for _, c := range visible {
			val := r.Rows[i][c]
			st := sFg
			if val.Null {
				st = sFaint.Italic(true)
			}
			switch {
			case i == v.rRow && c == v.rCol && v.focus == 2:
				st = st.Background(cAcc).Foreground(cDark).Bold(true)
			case i == v.rRow:
				st = st.Background(cSel)
			}
			line += st.Render(cell(val.Text, widths[c])) + sFaint.Render("│")
		}
		body = append(body, zone.Mark(fmt.Sprintf("db:r:%d", i), line))
	}
	return append(out, strings.Split(zone.Mark("db:grid", strings.Join(body, "\n")), "\n")...)
}

// cellText deixa o valor numa linha só, pra caber na grade.
func cellText(s string) string {
	return strings.NewReplacer("\r\n", "↵", "\n", "↵", "\t", " ").Replace(s)
}

// dbCardClick: clique num card de banco (botões Conectar/Editar, ou dois cliques).
func (m *Model) dbCardClick(msg tea.MouseMsg) tea.Cmd {
	for i, idx := range m.dbCards() {
		d := m.cfg.Databases[idx]
		z := zone.Get(fmt.Sprintf("dbcard:%d", i))
		if !z.InBounds(msg) {
			continue
		}
		m.focus = focusGrid
		m.cardSel = i
		// linha dos botões: borda(1) + 3 linhas de conteúdo
		if x, y := z.Pos(msg); y == 4 {
			if x >= 2 && x < 2+len(btnConnect) {
				return m.openDB(d)
			}
			if x >= 3+len(btnConnect) && x < 3+len(btnConnect)+len(btnEdit) {
				m.modal = newDBForm(m, idx, "")
				return nil
			}
		}
		id := fmt.Sprintf("dbcard:%d", i)
		if m.lastClickID == id && time.Since(m.lastClickAt) < 400*time.Millisecond {
			m.lastClickID = ""
			return m.openDB(d)
		}
		m.lastClickID, m.lastClickAt = id, time.Now()
		return nil
	}
	return nil
}
