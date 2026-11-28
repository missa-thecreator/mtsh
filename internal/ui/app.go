package ui

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	zone "github.com/lrstanley/bubblezone"

	"mtsh/internal/config"
	"mtsh/internal/fonts"
	"mtsh/internal/kube"
	"mtsh/internal/session"
	"mtsh/internal/vault"
)

type focusArea int

const (
	focusSide focusArea = iota
	focusGrid
	focusTabs // barra de abas (Início e sessões)
)

const (
	sideDefault = 30 // largura padrão da barra lateral (com a borda)
	sideMin     = 20
	cardH       = 6 // altura de um card (com bordas)
	cardMinW    = 30
)

type sshDoneMsg struct {
	name   string
	err    error
	reason string // última linha que o ssh escreveu no stderr
}

// tailWriter guarda só o final do que foi escrito, pra extrair o erro do ssh.
type tailWriter struct{ buf []byte }

func (t *tailWriter) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2048 {
		t.buf = t.buf[len(t.buf)-2048:]
	}
	return len(p), nil
}

func (t *tailWriter) lastLine() string {
	lines := strings.Split(strings.TrimSpace(string(t.buf)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

type Model struct {
	cfgPath string
	cfg     *config.File

	width, height int

	focus   focusArea
	open    map[string]bool // pastas abertas na árvore
	ctx     string          // pasta mostrada na área principal ("" = todas)
	sideSel int
	sideOff int
	cardSel int
	gridOff int // primeira linha de cards visível

	searching bool
	query     string

	toast    string
	toastErr bool

	lastClickID string
	lastClickAt time.Time

	mouseFrag bool // no meio de um evento de mouse que chegou partido (ver mouseJunk)

	dragging   bool // arrastando o mouse pra selecionar texto numa aba de sessão
	dragX      int  // onde o mouse está no arraste (coluna/linha da sessão)
	dragY      int
	autoRoll   bool // rolando sozinho com o mouse parado fora da aba (ver dragRollMsg)
	rollN      int  // tiques seguidos dessa rolagem (ela acelera com o tempo)
	resizing   bool // arrastando a borda da barra lateral
	dbResizing bool // arrastando a borda da lista de tabelas (aba de banco)

	modal modal        // janela aberta (nil = nenhuma)
	vault *vault.Vault // senhas salvas

	sessions []*session.Session // abas de sessão
	tab      int                // 0 = Início, i = sessions[i-1]

	iconStatus *fonts.Status // nil enquanto verifica

	version   string // versão em execução (ex: v0.2.1; "dev" no go run)
	newerTag  string // versão mais nova disponível ("" = nenhuma)
	updatedTo string // versão já instalada nesta sessão (vale ao reabrir)

	sftp   map[*session.Session]*sftpView // gerenciador de arquivos de cada aba
	dbTabs []*dbView                      // abas de banco (ficam depois das de servidor)
	dbMode bool                           // área principal mostrando os bancos (linha Bancos do menu)

	kubeMode   bool                              // área principal mostrando os clusters (linha Clusters do menu)
	kubeLoaded bool                              // já leu o kubeconfig
	kubeCtxs   []kube.Context                    // clusters do kubeconfig
	kubeErr    string                            // erro ao ler o kubeconfig (ou kubectl ausente)
	kubeVis    map[*session.Session]*kubeView    // visualização (alt+v) da aba de terminal de cada cluster
	kubeSess   map[*session.Session]*kubeSession // abas de terminal que são shell/logs de pod
}

// hostMode: a área principal mostra os servidores (nem Bancos nem Clusters).
func (m *Model) hostMode() bool { return !m.dbMode && !m.kubeMode }

func New(cfgPath string, cfg *config.File, v *vault.Vault, version string) Model {
	zone.NewGlobal()
	m := Model{cfgPath: cfgPath, cfg: cfg, vault: v, version: version, sftp: map[*session.Session]*sftpView{}, kubeSess: map[*session.Session]*kubeSession{}, kubeVis: map[*session.Session]*kubeView{}, focus: focusGrid, sideSel: 1}
	m.open = openFolders(cfg)
	return m
}

// openFolders diz quais pastas da árvore estão abertas (as que não estão em Collapsed).
func openFolders(cfg *config.File) map[string]bool {
	closed := map[string]bool{}
	for _, f := range cfg.Collapsed {
		closed[f] = true
	}
	open := map[string]bool{}
	for _, f := range cfg.Folders {
		open[f] = !closed[f]
	}
	return open
}

func (m Model) Init() tea.Cmd { return tea.Batch(checkIcons, checkUpdate(m.version), loadKubeContexts) }

// cards devolve os hosts mostrados na área principal.
func (m *Model) cards() []config.Host {
	var out []config.Host
	q := strings.ToLower(m.query)
	// "#tag" filtra por tag: exata se existir, senão pelo começo (enquanto digita)
	if strings.HasPrefix(q, "#") && len(q) > 1 {
		tag := q[1:]
		exact := hostHasTag(m.cfg, tag)
		for _, h := range m.cfg.Hosts {
			if matchTag(h, tag, exact) {
				out = append(out, h)
			}
		}
		return out
	}
	for _, h := range m.cfg.Hosts {
		if q != "" {
			hay := strings.ToLower(strings.Join(append([]string{h.Name, h.Host, h.Folder}, h.Tags...), " "))
			if strings.Contains(hay, q) {
				out = append(out, h)
			}
		} else if h.InFolder(m.ctx) {
			out = append(out, h)
		}
	}
	return out
}

// ---- layout ----

func (m *Model) bodyH() int { return max(1, m.height-2) }

// sideW é a largura da barra lateral (com a borda), escolhida arrastando a borda.
func (m Model) sideW() int {
	w := m.cfg.SideWidth
	if w == 0 {
		w = sideDefault
	}
	return max(sideMin, min(w, m.width-cardMinW-3))
}

func (m *Model) mainW() int { return max(cardMinW, m.width-m.sideW()-3) }
func (m *Model) cols() int  { return min(4, max(1, (m.mainW()+1)/(cardMinW+1))) }
func (m *Model) cardW() int { c := m.cols(); return (m.mainW() - (c - 1)) / c }
func (m *Model) gridRows() int {
	return max(1, (m.bodyH()-2)/cardH)
}
func (m *Model) treeVisible() int { return max(1, m.bodyH()-5) }

// clamp mantém seleções dentro dos limites e a rolagem acompanhando.
func (m *Model) clamp() {
	rows := m.treeRows()
	m.sideSel = min(max(0, m.sideSel), len(rows)-1)
	tv := m.treeVisible()
	if m.sideSel < m.sideOff {
		m.sideOff = m.sideSel
	}
	if m.sideSel >= m.sideOff+tv {
		m.sideOff = m.sideSel - tv + 1
	}
	// lista encolheu (pastas fechadas): desce a rolagem pra não sobrar linha vazia embaixo
	m.sideOff = min(m.sideOff, max(0, len(rows)-tv))

	n := len(m.cards())
	if m.dbMode {
		n = len(m.cfg.Databases)
	}
	if m.kubeMode {
		n = len(m.kubeCtxs)
	}
	m.cardSel = min(max(0, m.cardSel), max(0, n-1))
	row, vis := m.cardSel/m.cols(), m.gridRows()
	if row < m.gridOff {
		m.gridOff = row
	}
	if row >= m.gridOff+vis {
		m.gridOff = row - vis + 1
	}
	m.gridOff = min(m.gridOff, max(0, (n+m.cols()-1)/m.cols()-vis))
}

func (m *Model) say(msg string, isErr bool) { m.toast, m.toastErr = msg, isErr }

// ---- ações ----

// connectFullscreen conecta do jeito antigo: o ssh ocupa o terminal todo
// e o mtsh volta quando a sessão termina.
func (m *Model) connectFullscreen(h config.Host) tea.Cmd {
	c, ctl, err := m.sshCommand(h)
	if err != nil {
		m.say(err.Error(), true)
		return nil
	}
	m.say("conectando em "+h.Name+"…", false)
	tail := &tailWriter{}
	c.Stderr = io.MultiWriter(os.Stderr, tail)
	var finished atomic.Bool
	run := tea.ExecProcess(c, func(err error) tea.Msg {
		finished.Store(true)
		return sshDoneMsg{h.Name, err, tail.lastLine()}
	})
	return tea.Batch(run, detectOS(h, ctl, finished.Load))
}

// activateSide aplica a linha selecionada da árvore na área principal.
// toggle=true abre/fecha pasta ou conecta no host.
func (m *Model) activateSide(toggle bool) tea.Cmd {
	rows := m.treeRows()
	if m.sideSel >= len(rows) {
		return nil
	}
	r := rows[m.sideSel]
	m.query = ""
	if r.kind != rowImport && r.kind != rowDBs && r.kind != rowKube {
		if !m.hostMode() {
			m.cardSel, m.gridOff = 0, 0
		}
		m.dbMode, m.kubeMode = false, false
	}
	switch r.kind {
	case rowImport:
		if toggle {
			m.modal = newImportModal()
		}
	case rowDBs:
		if !m.dbMode {
			m.cardSel, m.gridOff = 0, 0
		}
		m.dbMode, m.kubeMode = true, false
		return nil
	case rowKube:
		if !m.kubeMode {
			m.cardSel, m.gridOff = 0, 0
		}
		m.dbMode, m.kubeMode = false, true
		if toggle || !m.kubeLoaded {
			return loadKubeContexts // relê o kubeconfig (pode ter cluster novo)
		}
		return nil
	case rowAll:
		m.ctx = ""
	case rowFolder:
		if toggle {
			m.open[r.path] = !m.open[r.path]
		}
		m.ctx = r.path
		m.cardSel, m.gridOff = 0, 0
	case rowHost:
		m.ctx = r.host.Folder
		for i, h := range m.cards() {
			if h.Name == r.host.Name {
				m.cardSel = i
			}
		}
		if toggle {
			return m.connect(r.host)
		}
	}
	return nil
}

// persist grava a config; em caso de erro mostra no rodapé e devolve false.
func (m *Model) persist() bool {
	err := m.cfg.Save(m.cfgPath)
	if errors.Is(err, config.ErrChanged) {
		err = m.reloadCfg()
	}
	if err != nil {
		m.say("erro ao salvar: "+err.Error(), true)
		return false
	}
	return true
}

// reloadCfg troca a config da memória pela do disco, quando outra janela do
// mtsh salvou antes. A alteração que esta janela tentou salvar se perde, e o
// erro devolvido avisa pra refazer.
func (m *Model) reloadCfg() error {
	fresh, err := config.Load(m.cfgPath)
	if err != nil {
		return fmt.Errorf("%w, e não deu pra recarregar: %w", config.ErrChanged, err)
	}
	*m.cfg = *fresh
	m.open = openFolders(m.cfg)
	m.clamp()
	return fmt.Errorf("%w; recarreguei, refaça a última alteração", config.ErrChanged)
}

func (m *Model) selectCard(name string) {
	for i, h := range m.cards() {
		if h.Name == name {
			m.cardSel = i
		}
	}
}

func (m *Model) selectTreeFolder(path string) {
	for i, r := range m.treeRows() {
		if (path == "" && r.kind == rowAll) || (r.kind == rowFolder && r.path == path) {
			m.sideSel = i
		}
	}
}

// currentFolder é a pasta onde um novo item deve nascer.
func (m *Model) currentFolder() string {
	if m.focus == focusSide {
		rows := m.treeRows()
		switch r := rows[m.sideSel]; r.kind {
		case rowFolder:
			return r.path
		case rowHost:
			return r.host.Folder
		}
		return ""
	}
	return m.ctx
}

// selectedHost devolve o servidor selecionado (na árvore ou nos cards).
func (m *Model) selectedHost() (config.Host, bool) {
	if m.focus == focusSide {
		if r := m.treeRows()[m.sideSel]; r.kind == rowHost {
			return r.host, true
		}
		return config.Host{}, false
	}
	cards := m.cards()
	if m.cardSel < len(cards) {
		return cards[m.cardSel], true
	}
	return config.Host{}, false
}

func (m *Model) openNewHost() { m.modal = newHostModal(m, nil, m.currentFolder()) }

func (m *Model) openEdit(h config.Host) { m.modal = newHostModal(m, &h, h.Folder) }

func (m *Model) openNewFolder() { m.modal = newFolderModal(m.currentFolder()) }

// askDelete pergunta antes de apagar o servidor ou a pasta selecionada.
func (m *Model) askDelete() {
	if m.focus == focusSide {
		if r := m.treeRows()[m.sideSel]; r.kind == rowFolder {
			m.askDeleteFolder(r.path)
			return
		}
	}
	h, ok := m.selectedHost()
	if !ok {
		return
	}
	m.modal = &confirmModal{
		title: "Apagar servidor", okLabel: "Apagar",
		text: "Apagar " + h.Name + "?\nA chave e a senha salvas dele também somem.",
		onOK: func(m *Model) tea.Cmd {
			m.deleteHost(h)
			return nil
		},
	}
}

func (m *Model) askDeleteFolder(path string) {
	if n := m.cfg.Count(path); n > 0 {
		m.say(fmt.Sprintf("a pasta %s tem %d servidores; mova ou apague eles antes", config.Base(path), n), true)
		return
	}
	m.modal = &confirmModal{
		title: "Apagar pasta", okLabel: "Apagar",
		text: "Apagar a pasta " + config.Base(path) + "?",
		onOK: func(m *Model) tea.Cmd {
			m.cfg.DeleteFolder(path)
			if m.persist() {
				m.ctx = config.Parent(path)
				m.selectTreeFolder(m.ctx)
				m.say("pasta "+config.Base(path)+" apagada", false)
			}
			return nil
		},
	}
}

func (m *Model) deleteHost(h config.Host) {
	var keep []config.Host
	for _, x := range m.cfg.Hosts {
		if x.Name != h.Name {
			keep = append(keep, x)
		}
	}
	m.cfg.Hosts = keep
	if !m.persist() {
		return
	}
	if h.Key != "" && filepath.Dir(config.ExpandHome(h.Key)) == config.KeysDir(m.cfgPath) {
		os.Remove(config.ExpandHome(h.Key))
	}
	if err := m.vault.Delete(h.Name); err != nil {
		m.say(h.Name+" apagado, mas a senha continuou salva: "+err.Error(), true)
		return
	}
	m.say(h.Name+" apagado", false)
}

// ---- update ----

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if mm, ok := msg.(tea.MouseMsg); ok {
		// só aparece com MTSH_DEBUG=arquivo.log
		log.Printf("mouse: x=%d y=%d botão=%v ação=%v", mm.X, mm.Y, mm.Button, mm.Action)
	}
	if k, ok := msg.(tea.KeyMsg); ok && m.mouseJunk(k) {
		return m, nil
	}
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resizeSessions()

	case sessionOutputMsg:
		// a tela é redesenhada sozinha; só volta a escutar
		cmd = listen(msg.s)

	case sessionExitMsg:
		m.onSessionExit(msg.s)

	case dragRollMsg:
		m.autoRoll = false
		if msg.s == m.current() {
			cmd = m.dragRoll(msg.s)
		}

	case osDetectedMsg:
		m.onOSDetected(msg)

	case sftpReadyMsg, sftpDoneMsg, sftpTickMsg:
		cmd = m.onSftpMsg(msg)

	case winHomeMsg:
		m.onWinHome(msg)

	case dbConnectedMsg, dbResultMsg, dbObjectsMsg, dbSwitchedMsg:
		cmd = m.onDBMsg(msg)

	case dbExportedMsg, dbExportTickMsg:
		cmd = m.onDBExportMsg(msg)

	case kubeContextsMsg, kubeNSMsg, kubePodsMsg, kubeTickMsg, kubeDescribeMsg, kubeTableMsg, kubeActionMsg:
		cmd = m.onKubeMsg(msg)

	case iconStatusMsg:
		m.onIconStatus(msg.st)

	case iconInstallMsg:
		cmd = m.onIconInstall(msg)

	case updateAvailableMsg:
		m.onUpdateAvailable(msg.tag)

	case updateAppliedMsg:
		m.onUpdateApplied(msg)

	case copiedMsg:
		m.onCopied(msg)

	case pastedMsg:
		m.onPasted(msg)

	case sshDoneMsg:
		var ee *exec.ExitError
		switch {
		case msg.err == nil:
			m.say("sessão em "+msg.name+" encerrada", false)
		case errors.As(msg.err, &ee) && ee.ExitCode() == 255:
			reason := msg.reason
			if reason == "" {
				reason = "o ssh saiu com erro"
			}
			m.say("não deu pra conectar em "+msg.name+": "+reason, true)
		case errors.As(msg.err, &ee):
			m.say(fmt.Sprintf("sessão em %s encerrada (código %d)", msg.name, ee.ExitCode()), false)
		default:
			m.say("erro ao abrir o ssh: "+msg.err.Error(), true)
		}
		// o Bubble Tea (v1.3.x) não religa o mouse ao voltar de um ExecProcess
		cmd = tea.EnableMouseCellMotion

	case tea.MouseMsg:
		if m.modal != nil {
			cmd = m.updateModal(msg)
		} else {
			cmd = m.handleMouse(msg)
		}

	case tea.KeyMsg:
		switch {
		case m.modal != nil:
			cmd = m.updateModal(msg)
		case m.current() != nil:
			// numa aba de sessão o teclado vai pro servidor (inclusive ctrl+c)
			cmd = m.sessionKey(msg)
		case m.currentDB() != nil:
			cmd = m.dbKey(m.currentDB(), msg)
		case msg.String() == "ctrl+c":
			cmd = m.askQuit()
		case m.searching:
			m.handleSearchKey(msg)
		default:
			cmd = m.handleKey(msg)
		}

	default:
		// piscar do cursor e outras mensagens dos campos de texto
		if m.modal != nil {
			cmd = m.updateModal(msg)
		} else if s := m.current(); s != nil {
			// teclas que o Bubble Tea não conhece, como shift+PgUp/PgDn
			if seq, ok := unknownCSI(msg); ok {
				m.sessionCSI(s, seq)
			}
		}
	}
	m.clamp()
	m.syncCollapsed()
	return m, cmd
}

// syncCollapsed grava quais pastas estão fechadas, pra árvore voltar igual ao
// reabrir o mtsh. Só salva quando muda.
func (m *Model) syncCollapsed() {
	var closed []string
	for _, f := range m.cfg.Folders {
		if !m.open[f] {
			closed = append(closed, f)
		}
	}
	if !slices.Equal(closed, m.cfg.Collapsed) {
		m.cfg.Collapsed = closed
		m.persist()
	}
}

func (m *Model) updateModal(msg tea.Msg) tea.Cmd {
	cur := m.modal
	cmd, done := cur.update(m, msg)
	// a própria janela pode ter trocado m.modal (ex: abrir outra janela)
	if done && m.modal == cur {
		m.modal = nil
	}
	return cmd
}

func (m *Model) handleSearchKey(msg tea.KeyMsg) {
	switch msg.Type {
	case tea.KeyEsc:
		m.searching, m.query = false, ""
	case tea.KeyEnter:
		m.searching = false
		m.focus = focusGrid
	case tea.KeyBackspace:
		if r := []rune(m.query); len(r) > 0 {
			m.query = string(r[:len(r)-1])
		}
	case tea.KeyRunes, tea.KeySpace:
		m.query += string(msg.Runes)
		m.cardSel, m.gridOff = 0, 0
	}
}

func (m *Model) handleKey(msg tea.KeyMsg) tea.Cmd {
	m.toast = ""
	k := msg.String()
	if len(k) == 1 && k >= "1" && k <= "9" {
		if i := int(k[0] - '0'); i <= m.tabCount() {
			m.tab = i
		}
		return nil
	}
	switch k {
	case "q":
		return m.askQuit()
	case ",":
		m.modal = &settingsModal{}
		return checkIcons
	case "t":
		// conectar em tela cheia, do jeito antigo
		if h, ok := m.selectedHost(); ok {
			return m.connectFullscreen(h)
		}
		return nil
	case "tab", "shift+tab":
		if m.focus == focusSide {
			m.focus = focusGrid
		} else {
			m.focus = focusSide
		}
		return nil
	case "/":
		m.searching, m.query = true, ""
		return nil
	case "a":
		if m.kubeMode {
			m.say("os clusters vêm do kubeconfig: configure no kubectl e aperte r", false)
			return nil
		}
		if m.dbMode {
			m.modal = newDBForm(m, -1)
			return nil
		}
		m.openNewHost()
		return nil
	case "n":
		m.openNewFolder()
		return nil
	case "e":
		if m.kubeMode {
			return nil
		}
		if m.dbMode {
			if m.focus == focusGrid && m.cardSel < len(m.cfg.Databases) {
				m.modal = newDBForm(m, m.cardSel)
			}
			return nil
		}
		if m.focus == focusSide {
			if r := m.treeRows()[m.sideSel]; r.kind == rowFolder {
				m.modal = editFolderModal(m, r.path)
				return nil
			}
		}
		if h, ok := m.selectedHost(); ok {
			m.openEdit(h)
		}
		return nil
	case "d", "delete":
		if m.kubeMode {
			return nil
		}
		if m.dbMode {
			if m.focus == focusGrid && m.cardSel < len(m.cfg.Databases) {
				m.askDeleteDB(m.cardSel)
			}
			return nil
		}
		m.askDelete()
		return nil
	case "esc":
		// com filtro de busca, o esc só limpa; sem filtro, pergunta se sai (como o q)
		if m.query != "" {
			m.query = ""
			return nil
		}
		return m.askQuit()
	}

	if m.focus == focusTabs {
		switch k {
		case "down", "j", "enter":
			m.focus = focusSide
		case "right", "l":
			// abre a primeira sessão; de lá, ctrl+b volta pro Início
			if m.tabCount() > 0 {
				m.tab, m.focus = 1, focusSide
			}
		}
		return nil
	}

	if m.focus == focusSide {
		rows := m.treeRows()
		switch k {
		case "up", "k":
			if m.sideSel == 0 {
				m.focus = focusTabs // do topo da árvore sobe pra barra de abas
				return nil
			}
			m.sideSel--
			m.clamp()
			return m.activateSide(false)
		case "down", "j":
			m.sideSel++
			m.clamp()
			return m.activateSide(false)
		case "enter", " ":
			return m.activateSide(true)
		case "right", "l":
			if r := rows[m.sideSel]; r.kind == rowFolder && !m.open[r.path] {
				m.open[r.path] = true
			} else {
				m.focus = focusGrid
			}
		case "left", "h":
			r := rows[m.sideSel]
			if r.kind == rowFolder && m.open[r.path] {
				m.open[r.path] = false
			} else if p := parentOf(r); p != "" {
				for i, x := range rows {
					if x.kind == rowFolder && x.path == p {
						m.sideSel = i
					}
				}
				m.open[p] = false
				m.ctx = p
			}
		}
		return nil
	}

	if m.dbMode {
		return m.dbGridKey(k)
	}
	if m.kubeMode {
		return m.kubeGridKey(k)
	}
	cards := m.cards()
	cols := m.cols()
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
		if m.cardSel+cols < len(cards) {
			m.cardSel += cols
		}
	case "up", "k":
		if m.cardSel-cols >= 0 {
			m.cardSel -= cols
		}
	case "enter":
		if m.cardSel < len(cards) {
			return m.connect(cards[m.cardSel])
		}
	}
	return nil
}

func parentOf(r treeRow) string {
	switch r.kind {
	case rowFolder:
		return config.Parent(r.path)
	case rowHost:
		return r.host.Folder
	}
	return ""
}

func (m *Model) resizeSessions() {
	cols, rows := m.termSize()
	for _, s := range m.sessions {
		s.Resize(cols, rows)
	}
}

func (m *Model) handleMouse(msg tea.MouseMsg) tea.Cmd {
	// arrastar a borda da barra lateral muda a largura dela
	switch {
	case m.resizing && msg.Action == tea.MouseActionMotion:
		if w := max(sideMin, min(msg.X+1, m.width-cardMinW-3)); w != m.sideW() {
			m.cfg.SideWidth = w
			m.resizeSessions()
		}
		return nil
	case m.resizing && msg.Action == tea.MouseActionRelease:
		m.resizing = false
		m.persist()
		return nil
	case msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft &&
		msg.X == m.sideW()-1 && msg.Y > 0 && msg.Y < m.height-1:
		m.resizing = true
		return nil
	}
	if s := m.current(); s != nil {
		if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
			// clicar no Ssh/Sftp da barra de título troca a vista (só se não for a atual)
			if v := m.sftpOf(s); v != nil && (!v.on && zone.Get("sess:sftp").InBounds(msg) || v.on && zone.Get("sess:ssh").InBounds(msg)) {
				return m.toggleSftp(s)
			}
		}
		if v := m.kubeVis[s]; v != nil && msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft &&
			(!v.on && zone.Get("sess:visual").InBounds(msg) || v.on && zone.Get("sess:term").InBounds(msg)) {
			return m.toggleKubeVisual(s)
		}
		if v := m.currentKube(); v != nil {
			if cmd, ok := m.kubeMouse(v, msg); ok {
				return cmd
			}
		} else if v := m.sftpOf(s); v != nil && v.on {
			if cmd, ok := m.sftpMouse(v, msg); ok {
				return cmd
			}
		} else if cmd, ok := m.sessionMouse(s, msg); ok {
			return cmd
		}
	}
	if v := m.currentDB(); v != nil {
		if cmd, ok := m.dbMouse(v, msg); ok {
			return cmd
		}
	}

	switch msg.Button {
	case tea.MouseButtonWheelUp, tea.MouseButtonWheelDown:
		if msg.Action != tea.MouseActionPress {
			return nil
		}
		d := 1
		if msg.Button == tea.MouseButtonWheelUp {
			d = -1
		}
		if s := m.current(); s != nil {
			if msg.X >= m.sideW() {
				m.scrollSession(s, -d*3) // rodinha pra cima (d=-1) sobe 3 linhas
			}
			return nil
		}
		if m.tab != 0 && msg.X >= m.sideW() {
			return nil // aba de banco: a rodinha fora da lista e da grade não faz nada
		}
		if msg.X < m.sideW() {
			m.sideSel += d
			m.clamp()
			return m.activateSide(false)
		}
		m.cardSel += d * m.cols()
		return nil
	case tea.MouseButtonLeft:
		if msg.Action != tea.MouseActionPress {
			return nil
		}
	default:
		return nil
	}

	// abas
	for i := 0; i <= m.tabCount(); i++ {
		if i > 0 && zone.Get(fmt.Sprintf("tabx:%d", i)).InBounds(msg) {
			if i > len(m.sessions) {
				m.closeDBTab(m.dbTabs[i-len(m.sessions)-1])
			} else {
				m.closeTab(i)
			}
			return nil
		}
		if zone.Get(fmt.Sprintf("tab:%d", i)).InBounds(msg) {
			m.tab = i
			return nil
		}
	}
	if m.tab != 0 {
		// numa aba só a barra lateral responde ao clique (volta pro Início)
		if msg.X >= m.sideW() {
			return nil
		}
		m.tab = 0
	}

	m.toast = ""
	if zone.Get("act:new").InBounds(msg) && m.hostMode() {
		m.focus = focusGrid
		m.openNewHost()
		return nil
	}
	if zone.Get("act:newdb").InBounds(msg) && m.dbMode {
		m.focus = focusGrid
		m.modal = newDBForm(m, -1)
		return nil
	}
	if zone.Get("act:settings").InBounds(msg) {
		m.tab = 0
		m.modal = &settingsModal{}
		return checkIcons
	}
	if zone.Get("act:editfolder").InBounds(msg) && m.ctx != "" {
		m.modal = editFolderModal(m, m.ctx)
		return nil
	}
	if zone.Get("act:folder").InBounds(msg) {
		m.openNewFolder()
		return nil
	}
	if zone.Get("act:search").InBounds(msg) {
		m.searching, m.query = true, ""
		return nil
	}
	for i := range m.treeRows() {
		if zone.Get(fmt.Sprintf("tree:%d", i)).InBounds(msg) {
			m.focus = focusSide
			m.sideSel = i
			// clicar numa pasta já selecionada abre/fecha; num host, dois cliques conectam
			id := fmt.Sprintf("tree:%d", i)
			again := m.lastClickID == id
			dbl := again && time.Since(m.lastClickAt) < 400*time.Millisecond
			m.lastClickID, m.lastClickAt = id, time.Now()
			r := m.treeRows()[i]
			return m.activateSide(r.kind == rowImport || (r.kind == rowFolder && again) || (r.kind == rowHost && dbl))
		}
	}
	if m.dbMode {
		return m.dbCardClick(msg)
	}
	if m.kubeMode {
		return m.kubeCardClick(msg)
	}
	for i, h := range m.cards() {
		z := zone.Get(fmt.Sprintf("card:%d", i))
		if !z.InBounds(msg) {
			continue
		}
		m.focus = focusGrid
		m.cardSel = i
		x, y := z.Pos(msg)
		// linha das tags (borda + nome + endereço): clicar numa tag filtra por ela
		if y == 3 {
			_, spans := cardTagsLine(h, m.cardW()-4)
			for _, s := range spans {
				if x-2 >= s.start && x-2 < s.end {
					m.query, m.searching = "#"+s.tag, false
					m.cardSel, m.gridOff = 0, 0
					m.say("mostrando servidores com a tag "+s.tag+" · esc limpa", false)
					return nil
				}
			}
		}
		// linha dos botões: borda(1) + 3 linhas de conteúdo
		if y == 4 {
			if x >= 2 && x < 2+len(btnConnect) {
				return m.connect(h)
			}
			if x >= 3+len(btnConnect) && x < 3+len(btnConnect)+len(btnEdit) {
				m.openEdit(h)
				return nil
			}
		}
		id := fmt.Sprintf("card:%d", i)
		if m.lastClickID == id && time.Since(m.lastClickAt) < 400*time.Millisecond {
			m.lastClickID = ""
			return m.connect(h)
		}
		m.lastClickID, m.lastClickAt = id, time.Now()
		return nil
	}
	return nil
}
