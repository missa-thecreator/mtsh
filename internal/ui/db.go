package ui

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mtsh/internal/config"
	"mtsh/internal/dbconn"
	"mtsh/internal/session"
)

// ---- caminho até o banco ----

// openTunnel pede ao ssh mestre (socket ctl) pra encaminhar uma porta local
// pro banco, como o servidor o enxerga. Não loga de novo.
func openTunnel(ctl, target, host string, port int) (addr string, closeFn func(), err error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	local := l.Addr().(*net.TCPAddr).Port
	l.Close() // shortcut: outra coisa pode pegar a porta nesse meio-tempo; o ssh aí falha e a pessoa tenta de novo
	if strings.Contains(host, ":") {
		host = "[" + host + "]" // IPv6
	}
	spec := fmt.Sprintf("127.0.0.1:%d:%s:%d", local, host, port)
	if out, err := exec.Command("ssh", "-S", ctl, "-O", "forward", "-L", spec, target).CombinedOutput(); err != nil {
		return "", nil, fmt.Errorf("não deu pra abrir o túnel: %s", strings.TrimSpace(string(out)))
	}
	closeFn = func() { exec.Command("ssh", "-S", ctl, "-O", "cancel", "-L", spec, target).Run() }
	return fmt.Sprintf("127.0.0.1:%d", local), closeFn, nil
}

// startMaster abre uma conexão SSH em segundo plano (sem shell) só pra
// carregar o túnel. Sem terminal: entra com a chave ou com a senha salva.
func startMaster(c *exec.Cmd, ctl string) error {
	var stderr bytes.Buffer
	c.Stderr = &stderr
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // sem terminal: o ssh nunca pergunta nada na tela do mtsh
	if err := c.Start(); err != nil {
		return err
	}
	exited := make(chan struct{})
	go func() { c.Wait(); close(exited) }()
	deadline := time.After(30 * time.Second)
	for {
		if _, err := os.Stat(ctl); err == nil {
			return nil
		}
		select {
		case <-exited:
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = "o ssh saiu sem dizer o motivo"
			}
			return fmt.Errorf("não conectou no servidor: %s", msg)
		case <-deadline:
			c.Process.Kill()
			return errors.New("o servidor não respondeu em 30s")
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// ---- estado ----

type dbConn struct {
	db      *sql.DB
	close   func() // fecha o túnel (e o ssh em segundo plano, se foi aberto pra isso)
	current string // base atual
	items   []dbconn.Item
	listDBs bool // mostrando as bases em vez das tabelas

	addr, pass string // pra reconectar em outra base (o Postgres não troca de base na mesma conexão)
}

func (c *dbConn) shutdown() {
	c.db.Close()
	c.close()
}

// colSpan: a coluna col ocupa as células [x0, x1) da linha da grade.
type colSpan struct{ col, x0, x1 int }

// dbView é uma aba de banco.
type dbView struct {
	cfg        config.Database
	closed     bool
	focus      int // 0 lista, 1 editor, 2 resultado
	sel, off   int // lista
	conn       *dbConn
	connecting bool

	editor    *sqlEditor
	edDrag    bool               // arrastando o mouse no editor (selecionando)
	running   context.CancelFunc // comando em andamento (nil = nenhum)
	runText   string
	exporting *atomic.Int64 // export em andamento: linhas gravadas até agora

	res              *dbconn.Result
	resStmt          string    // a consulta que gerou res (o export roda de novo)
	rRow, rCol, rOff int       // célula destacada e primeira linha à vista
	cOff             int       // primeira coluna à vista
	colSpans         []colSpan // onde cada coluna à vista foi desenhada (pro clique)
	lastClick        time.Time // último clique na grade (dois rápidos = abrir)

	msg    string
	msgErr bool

	savePass *string // senha digitada ao conectar, pra salvar se der certo
}

func newDBView(cfg config.Database) *dbView {
	ed := newSQLEditor("SELECT * FROM …;   (F5 roda o comando onde está o cursor)")
	return &dbView{cfg: cfg, editor: ed}
}

func (v *dbView) say(text string, isErr bool) { v.msg, v.msgErr = text, isErr }

func (v *dbView) close() {
	v.closed = true
	if v.running != nil {
		v.running()
	}
	if v.conn != nil {
		go v.conn.shutdown()
		v.conn = nil
	}
}

func (v *dbView) setFocus(f int) {
	if v.conn == nil {
		f = 0
	}
	v.focus = f
	if f == 1 {
		v.editor.Focus()
	} else {
		v.editor.Blur()
	}
}

// ---- abas de banco (depois das de servidor) ----

func (m *Model) currentDB() *dbView {
	i := m.tab - len(m.sessions) - 1
	if i < 0 || i >= len(m.dbTabs) {
		return nil
	}
	return m.dbTabs[i]
}

func (m *Model) tabCount() int { return len(m.sessions) + len(m.dbTabs) }

func (m *Model) dbTabOpen(name string) bool {
	for _, v := range m.dbTabs {
		if v.cfg.Name == name {
			return true
		}
	}
	return false
}

// openDB abre o banco numa aba (ou vai pra aba dele, se já estiver aberta).
func (m *Model) openDB(d config.Database) tea.Cmd {
	for i, v := range m.dbTabs {
		if v.cfg.Name == d.Name {
			m.tab = len(m.sessions) + i + 1
			return nil
		}
	}
	v := newDBView(d)
	m.dbTabs = append(m.dbTabs, v)
	m.tab = m.tabCount()
	m.toast = ""
	return m.dbConnect(v)
}

func (m *Model) closeDBTab(v *dbView) {
	for i, x := range m.dbTabs {
		if x != v {
			continue
		}
		v.close()
		idx := len(m.sessions) + i + 1
		m.dbTabs = append(m.dbTabs[:i], m.dbTabs[i+1:]...)
		switch {
		case m.tab == idx:
			m.tab = 0
		case m.tab > idx:
			m.tab--
		}
		return
	}
}

// ---- lista à esquerda ----

type dbRow struct {
	label  string
	kind   string // dbs, item
	index  int    // em conn.items
	faint  bool
	accent bool
}

func dbRows(v *dbView) []dbRow {
	if v.conn == nil {
		return nil
	}
	var rows []dbRow
	if !v.conn.listDBs && (v.cfg.Engine == dbconn.Postgres || v.conn.current != "") {
		rows = append(rows, dbRow{label: "‹ bases", kind: "dbs", faint: true})
	}
	for i, it := range v.conn.items {
		label := it.Name
		if it.IsDB {
			label += "/"
		}
		rows = append(rows, dbRow{label: label, kind: "item", index: i, accent: it.IsDB})
	}
	return rows
}

// ---- comandos em segundo plano ----

type dbConnectedMsg struct {
	v    *dbView
	conn *dbConn
	err  error
}

type dbResultMsg struct {
	v      *dbView
	stmt   string // o último comando rodado
	n      int    // quantos comandos rodaram (seleção com vários)
	res    dbconn.Result
	err    error
	reload bool // mudou estrutura ou base: recarrega a lista
}

// dbSwitchedMsg: reconectou em outra base (Postgres).
type dbSwitchedMsg struct {
	v       *dbView
	conn    *dbConn
	db      *sql.DB // nil se não deu
	current string
	items   []dbconn.Item
	err     error
}

// dbSwitchDB abre uma conexão nova na base name, pelo mesmo caminho (direto ou túnel).
func dbSwitchDB(v *dbView, c *dbConn, name string) tea.Cmd {
	cfg := v.cfg
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		db, err := dbconn.Open(ctx, cfg.Engine, c.addr, cfg.User, c.pass, name)
		if err != nil {
			return dbSwitchedMsg{v: v, conn: c, err: err}
		}
		cur, items, err := dbconn.Objects(ctx, db, cfg.Engine, false)
		return dbSwitchedMsg{v: v, conn: c, db: db, current: cur, items: items, err: err}
	}
}

type dbObjectsMsg struct {
	v       *dbView
	conn    *dbConn
	current string
	items   []dbconn.Item
	err     error
}

// aliveSession é a aba conectada do servidor, se houver.
func (m *Model) aliveSession(name string) *session.Session {
	for _, s := range m.sessions {
		if done, _ := s.Exited(); s.Name == name && !done {
			return s
		}
	}
	return nil
}

// masterCmd monta o ssh em segundo plano: o mesmo da aba (senha salva via
// askpass, socket de controle), mas sem shell (-N). Sem senha salva, só entra
// com chave/agente (BatchMode): não há terminal pra perguntar nada.
func (m *Model) masterCmd(h config.Host) (*exec.Cmd, string, error) {
	c, ctl, err := m.sshCommand(h)
	if err != nil {
		return nil, "", err
	}
	extra := []string{"-N"}
	if c.Env == nil {
		extra = append(extra, "-o", "BatchMode=yes")
	}
	c.Args = append(append([]string{c.Args[0]}, extra...), c.Args[1:]...)
	return c, ctl, nil
}

// dbConnect abre o caminho (túnel pelo servidor, ou direto) e conecta.
// Se a aba do servidor estiver aberta, o túnel passa pela conexão dela.
// Sem senha salva, pergunta antes (como o mysql -p).
func (m *Model) dbConnect(v *dbView) tea.Cmd {
	key := config.DBVaultKey(v.cfg.Name)
	if !m.vault.Has(key) {
		m.modal = newDBPassModal(v)
		return nil
	}
	pass, _ := m.vault.Get(key)
	return m.dbConnectWith(v, pass)
}

func (m *Model) dbConnectWith(v *dbView, pass string) tea.Cmd {
	cfg := v.cfg
	host, port := cfg.Host, cfg.Port
	if host == "" {
		host = "127.0.0.1"
	}
	if port == 0 {
		port = dbconn.DefaultPort(cfg.Engine)
	}
	if kctx, ok := cfg.KubeContext(); ok {
		return m.dbConnectKube(v, kctx, pass)
	}
	var ctl, target string
	var master *exec.Cmd
	if cfg.Via != "" {
		h, ok := m.hostByName(cfg.Via)
		if !ok {
			v.say("o servidor "+cfg.Via+" não existe mais: edite o banco e escolha outro acesso", true)
			return nil
		}
		target = h.Target()
		if s := m.aliveSession(h.Name); s != nil && m.sftp[s] != nil {
			ctl = m.sftp[s].ctl // reaproveita o login da aba aberta
		} else {
			c, newCtl, err := m.masterCmd(h)
			if err != nil {
				v.say(err.Error(), true)
				return nil
			}
			ctl, master = newCtl, c
		}
	}
	v.connecting = true
	v.say("conectando…", false)
	return func() tea.Msg {
		addr, closeT := net.JoinHostPort(host, strconv.Itoa(port)), func() {}
		if cfg.Via != "" {
			if master != nil {
				if err := startMaster(master, ctl); err != nil {
					if master.Env == nil {
						err = fmt.Errorf("%w (sem senha salva do servidor: salve a senha dele ou abra a aba do servidor antes)", err)
					}
					return dbConnectedMsg{v: v, err: err}
				}
			} else if !waitCtl(ctl, func() bool { return v.closed }) {
				return dbConnectedMsg{v: v, err: errors.New("a aba do servidor ainda não conectou")}
			}
			a, c, err := openTunnel(ctl, target, host, port)
			if err != nil {
				if master != nil {
					master.Process.Kill()
				}
				return dbConnectedMsg{v: v, err: err}
			}
			addr, closeT = a, c
			if master != nil {
				closeT = func() { c(); master.Process.Kill() }
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		db, err := dbconn.Open(ctx, cfg.Engine, addr, cfg.User, pass, cfg.DB)
		if err != nil {
			closeT()
			return dbConnectedMsg{v: v, err: err}
		}
		c := &dbConn{db: db, close: closeT, addr: addr, pass: pass}
		// sem base definida, mostra as bases pra escolher (o MySQL já faz isso sozinho)
		c.listDBs = cfg.Engine == dbconn.Postgres && cfg.DB == ""
		c.current, c.items, err = dbconn.Objects(ctx, db, cfg.Engine, c.listDBs)
		return dbConnectedMsg{v: v, conn: c, err: err}
	}
}

func dbReload(v *dbView, c *dbConn) tea.Cmd {
	listDBs, engine := c.listDBs, v.cfg.Engine
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cur, items, err := dbconn.Objects(ctx, c.db, engine, listDBs)
		return dbObjectsMsg{v, c, cur, items, err}
	}
}

// run roda os comandos em ordem (normalmente um só); ctrl+c cancela. Para no
// primeiro erro e mostra o resultado do último.
func (v *dbView) run(stmts ...string) tea.Cmd {
	if v.conn == nil || len(stmts) == 0 {
		return nil
	}
	if v.running != nil {
		v.say("espere o comando terminar (ctrl+c cancela)", true)
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.running, v.runText = cancel, strings.Join(stmts, "; ")
	v.say("", false)
	db := v.conn.db
	return func() tea.Msg {
		defer cancel()
		msg := dbResultMsg{v: v}
		for i, st := range stmts {
			res, err := dbconn.Run(ctx, db, st)
			msg.stmt, msg.res, msg.n = st, res, i+1
			msg.reload = msg.reload || err == nil && !res.IsQuery
			if errors.Is(ctx.Err(), context.Canceled) && err != nil {
				err = errors.New("cancelado")
			}
			if err != nil {
				if len(stmts) > 1 {
					err = fmt.Errorf("comando %d de %d: %w", i+1, len(stmts), err)
				}
				msg.err = err
				break
			}
		}
		return msg
	}
}

func (m *Model) onDBMsg(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case dbConnectedMsg:
		v := msg.v
		v.connecting = false
		if v.closed {
			if msg.conn != nil {
				go msg.conn.shutdown()
			}
			return nil
		}
		if msg.conn == nil {
			v.savePass = nil
			v.say("não conectou: "+msg.err.Error()+" · r tenta de novo", true)
			return nil
		}
		v.conn, v.sel, v.off = msg.conn, 0, 0
		v.say("conectado"+dbWhere(msg.conn), false)
		if v.savePass != nil { // pediu pra lembrar: só grava depois que a senha funcionou
			if err := m.vault.Set(config.DBVaultKey(v.cfg.Name), *v.savePass); err != nil {
				m.say("conectado, mas a senha não foi salva: "+err.Error(), true)
			}
			v.savePass = nil
		}
		if msg.err != nil {
			v.say("conectado, mas não deu pra listar as tabelas: "+msg.err.Error(), true)
		}
		v.setFocus(1)
	case dbSwitchedMsg:
		v := msg.v
		if v.closed || v.conn != msg.conn {
			if msg.db != nil {
				go msg.db.Close()
			}
			return nil
		}
		if msg.db == nil {
			v.say("não deu pra abrir a base: "+msg.err.Error(), true)
			return nil
		}
		old := v.conn.db
		v.conn.db, v.conn.current, v.conn.items, v.conn.listDBs = msg.db, msg.current, msg.items, false
		go old.Close()
		v.sel, v.off = 0, 0
		v.say("base "+msg.current, false)
		if msg.err != nil {
			v.say("base "+msg.current+", mas não deu pra listar as tabelas: "+msg.err.Error(), true)
		}
	case dbObjectsMsg:
		v := msg.v
		if v.closed || v.conn != msg.conn {
			return nil
		}
		if msg.err != nil {
			v.say("não deu pra listar: "+msg.err.Error(), true)
			return nil
		}
		v.conn.current, v.conn.items = msg.current, msg.items
		v.sel, v.off = max(0, min(v.sel, len(dbRows(v))-1)), 0
	case dbResultMsg:
		v := msg.v
		v.running = nil
		if v.closed {
			return nil
		}
		if msg.err != nil {
			v.say(msg.err.Error(), true)
			if msg.reload && v.conn != nil { // os comandos antes do erro podem ter mudado a estrutura
				return dbReload(v, v.conn)
			}
			return nil
		}
		r := msg.res
		v.res, v.resStmt = &r, ""
		if r.IsQuery {
			v.resStmt = msg.stmt
		}
		v.rRow, v.rCol, v.rOff, v.cOff = 0, 0, 0, 0
		took := r.Took.Round(time.Millisecond)
		switch {
		case r.IsQuery && r.Truncated:
			v.say(fmt.Sprintf("mostrando as %d primeiras linhas · %v", len(r.Rows), took), false)
		case r.IsQuery:
			v.say(fmt.Sprintf("%s · %v", plural(len(r.Rows), "linha", "linhas"), took), false)
		case useTarget(msg.stmt) != "":
			// trocar de base (MySQL/MariaDB): "base loja" diz mais que "0 linhas afetadas"
			v.say("base "+useTarget(msg.stmt), false)
		default:
			v.say(fmt.Sprintf("✓ %s · %v", plural(int(r.Affected), "linha afetada", "linhas afetadas"), took), false)
		}
		if msg.n > 1 {
			v.say(fmt.Sprintf("✓ %d comandos · último: %s", msg.n, v.msg), false)
		}
		if msg.reload && v.conn != nil {
			v.conn.listDBs = false
			return dbReload(v, v.conn)
		}
	}
	return nil
}

func dbWhere(c *dbConn) string {
	if c.current == "" {
		return ""
	}
	return " · base " + c.current
}

// ---- teclado da aba ----

func (m *Model) dbKey(v *dbView, k tea.KeyMsg) tea.Cmd {
	key := k.String()
	switch key {
	case "ctrl+b":
		m.tab = 0
		return nil
	case "ctrl+c":
		if v.running != nil {
			v.running()
		} else if t, _, ok := v.editor.Selection(); ok && v.focus == 1 {
			return copyCmd(t)
		}
		return nil
	case "f5", "ctrl+e":
		return m.dbRunAtCursor(v)
	case "tab", "shift+tab":
		if v.conn != nil {
			d := 1
			if key == "shift+tab" {
				d = 2
			}
			v.setFocus((v.focus + d) % 3)
		}
		return nil
	case "esc":
		if v.focus == 1 && v.editor.HasSelection() {
			v.editor.ClearSelection()
			return nil
		}
		if v.focus != 0 {
			v.setFocus(0)
			return nil
		}
		m.askCloseDB(v)
		return nil
	}
	if v.conn == nil {
		switch key {
		case "r", "enter":
			if !v.connecting {
				return m.dbConnect(v)
			}
		case "x", "ctrl+w":
			m.closeDBTab(v)
		}
		return nil
	}
	// digitou texto na lista ou no resultado: vai pro editor, sem perder a tecla
	if v.focus != 1 && (k.Type == tea.KeyRunes || k.Type == tea.KeySpace) && !k.Alt && !dbShortcut(v.focus, key) {
		v.setFocus(1)
		// cursor no fim de um texto que não termina em linha nova (ex: o SELECT de
		// uma tabela aberta): o comando novo começa na linha de baixo
		if val := v.editor.Value(); strings.TrimSpace(val) != "" && !strings.HasSuffix(val, "\n") &&
			v.editor.Offset() == len([]rune(val)) {
			v.editor.InsertString("\n")
		}
	}
	switch v.focus {
	case 1:
		_, edH := m.dbLayout()
		v.editor.Update(k, max(1, edH-2))
		return nil
	case 2:
		return m.dbResultKey(v, key)
	}
	return m.dbListKey(v, key)
}

// dbShortcut são as letras que já fazem algo na lista (0) e no resultado (2).
func dbShortcut(focus int, key string) bool {
	switch focus {
	case 0:
		return key == "j" || key == "k"
	case 2:
		return strings.Contains("hjklgGye", key) && len(key) == 1
	}
	return false
}

func (m *Model) askCloseDB(v *dbView) {
	m.modal = &confirmModal{
		title: "Fechar aba", okLabel: "Fechar", focusOK: true,
		text: "Fechar o banco " + v.cfg.Name + "?\nA conexão é encerrada.",
		onOK: func(m *Model) tea.Cmd { m.closeDBTab(v); return nil },
	}
}

func (m *Model) dbListKey(v *dbView, key string) tea.Cmd {
	rows := dbRows(v)
	n := m.dbListH()
	move := func(d int) {
		v.sel = max(0, min(len(rows)-1, v.sel+d))
		if v.sel < v.off {
			v.off = v.sel
		}
		if v.sel >= v.off+n {
			v.off = v.sel - n + 1
		}
	}
	switch key {
	case "up", "k":
		move(-1)
	case "down", "j":
		move(1)
	case "pgup":
		move(-n)
	case "pgdown":
		move(n)
	case "home":
		move(-len(rows))
	case "end":
		move(len(rows))
	case "enter":
		return m.dbOpenRow(v)
	case "ctrl+r":
		return dbReload(v, v.conn)
	}
	return nil
}

func (m *Model) dbOpenRow(v *dbView) tea.Cmd {
	rows := dbRows(v)
	if v.sel >= len(rows) {
		return nil
	}
	r := rows[v.sel]
	if r.kind == "dbs" {
		v.conn.listDBs = true
		v.sel = 0
		return dbReload(v, v.conn)
	}
	it := v.conn.items[r.index]
	if it.IsDB {
		if v.cfg.Engine == dbconn.Postgres {
			if v.running != nil {
				v.say("espere o comando terminar (ctrl+c cancela)", true)
				return nil
			}
			v.say("abrindo a base "+it.Name+"…", false)
			return dbSwitchDB(v, v.conn, it.Name)
		}
		return v.run(it.Query) // USE: a lista recarrega com as tabelas
	}
	// abre a tabela: o SELECT vai pro fim do editor, sem apagar o que estava lá
	text := strings.TrimRight(v.editor.Value(), "\n ")
	if text != "" {
		text += "\n"
	}
	v.editor.SetValue(text + it.Query)
	v.editor.CursorEnd()
	return v.run(it.Query)
}

// dbRunAtCursor roda o trecho selecionado no editor (todos os comandos dele) ou,
// sem seleção, o comando (separado por ;) onde está o cursor.
func (m *Model) dbRunAtCursor(v *dbView) tea.Cmd {
	if v.conn == nil {
		return nil
	}
	if t, _, ok := v.editor.Selection(); ok {
		var stmts []string
		for _, st := range dbconn.Split(t) {
			stmts = append(stmts, st.Text)
		}
		if len(stmts) == 0 {
			v.say("a seleção não tem nenhum comando", true)
			return nil
		}
		return v.run(stmts...)
	}
	st, ok := dbconn.At(v.editor.Value(), v.editor.Offset())
	if !ok {
		v.say("o editor está vazio", true)
		return nil
	}
	return v.run(st.Text)
}

func (m *Model) dbResultKey(v *dbView, key string) (cmd tea.Cmd) {
	r := v.res
	if r == nil || len(r.Columns) == 0 {
		return nil
	}
	n := m.dbGridH()
	switch key {
	case "up", "k":
		v.rRow--
	case "down", "j":
		v.rRow++
	case "pgup":
		v.rRow -= n
	case "pgdown":
		v.rRow += n
	case "left", "h":
		v.rCol--
	case "right", "l":
		v.rCol++
	case "home":
		v.rCol = 0
	case "end":
		v.rCol = len(r.Columns) - 1
	case "g":
		v.rRow = 0
	case "G":
		v.rRow = len(r.Rows) - 1
	case "y":
		if len(r.Rows) > 0 {
			cmd = copyCmd(r.Rows[v.rRow][v.rCol].Text)
		}
	case "e":
		if v.resStmt != "" {
			m.modal = newDBExportModal(v)
		}
	case "enter":
		if len(r.Rows) > 0 {
			c := r.Rows[v.rRow][v.rCol]
			m.modal = &valueModal{title: r.Columns[v.rCol], text: c.Text, null: c.Null}
		}
	}
	v.rRow = max(0, min(len(r.Rows)-1, v.rRow))
	v.rCol = max(0, min(len(r.Columns)-1, v.rCol))
	if v.rRow < v.rOff {
		v.rOff = v.rRow
	}
	if v.rRow >= v.rOff+n {
		v.rOff = v.rRow - n + 1
	}
	if v.rCol < v.cOff {
		v.cOff = v.rCol
	}
	return cmd
}

// ---- cadastro (área principal, linha Bancos do menu) ----

func (m *Model) dbIndex(name string) int {
	for i, d := range m.cfg.Databases {
		if d.Name == name {
			return i
		}
	}
	return -1
}

func (m *Model) askDeleteDB(i int) {
	d := m.cfg.Databases[i]
	m.modal = &confirmModal{
		title: "Apagar banco", okLabel: "Apagar",
		text: "Apagar o cadastro de " + d.Name + "?\nO banco em si não é alterado.",
		onOK: func(m *Model) tea.Cmd {
			j := m.dbIndex(d.Name)
			if j < 0 {
				return nil
			}
			prev := m.cfg.Databases
			m.cfg.Databases = append(append([]config.Database{}, prev[:j]...), prev[j+1:]...)
			if !m.persist() {
				m.cfg.Databases = prev
				return nil
			}
			m.vault.Delete(config.DBVaultKey(d.Name))
			m.say(d.Name+" apagado", false)
			return nil
		},
	}
}

// useTarget devolve a base de um comando "USE base" ("" se não for USE).
func useTarget(stmt string) string {
	f := strings.Fields(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(stmt), ";")))
	if len(f) != 2 || !strings.EqualFold(f[0], "use") {
		return ""
	}
	return strings.Trim(f[1], "`\"")
}
