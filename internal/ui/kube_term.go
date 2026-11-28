package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	zone "github.com/lrstanley/bubblezone"
	"github.com/mattn/go-runewidth"

	"mtsh/internal/config"
	"mtsh/internal/kube"
	"mtsh/internal/session"
)

// Abas de terminal do cluster: o terminal do cluster (shell local com o
// kubectl apontando pra ele), shell e logs de pods, kubectl edit e
// port-forward. Tudo roda numa session.Session, como o SSH.

// kubeSession diz o que uma aba de terminal mostra, quando é de um pod.
type kubeSession struct {
	kctx, ns, pod string
	logs          bool   // logs em vez de shell
	term          bool   // o terminal do cluster (shell local com o kubectl no cluster)
	edit          string // kubectl edit deste recurso (tipo/nome)
	container     string // shell/logs: o container (vazio = o padrão do pod)
	previous      bool   // logs do container anterior (antes do último reinício)
	selector      string // logs de todos os pods do seletor (um deployment)
	selLabel      string // de quem é o seletor, pro nome da aba

	forward       string // port-forward pra este alvo (svc/nome ou pod/nome)
	local, remote int    // portas do port-forward

	// busca (/) nos logs
	find     string
	finding  bool // digitando a busca
	findMiss bool // a última busca não achou

	kubeconfig string // kubeconfig provisório do terminal do cluster (apagado ao fechar)
}

func (k kubeSession) label() string {
	switch {
	case k.term:
		return "terminal"
	case k.forward != "":
		return fmt.Sprintf("túnel 127.0.0.1:%d → %s:%d (fechar a aba fecha o túnel)", k.local, k.forward, k.remote)
	case k.edit != "":
		return "editando no cluster (salvar e fechar aplica)"
	case k.logs:
		return "logs"
	}
	return "shell"
}

func (m *Model) kubeShell(v *kubeView, p kube.Pod) tea.Cmd {
	if len(p.Containers) > 1 {
		m.modal = &kubeContainerModal{v: v, p: p}
		return nil
	}
	return m.startKubeSession(kubeSession{kctx: v.kctx.Name, ns: p.Namespace, pod: p.Name})
}

// kubePrevLogs mostra os logs do container anterior (o que caiu).
func (m *Model) kubePrevLogs(v *kubeView, p kube.Pod) tea.Cmd {
	if p.Restarts == 0 {
		v.say(p.Name+" nunca reiniciou: não tem logs anteriores", true)
		return nil
	}
	if len(p.Containers) > 1 {
		m.modal = &kubeContainerModal{v: v, p: p, logs: true, previous: true}
		return nil
	}
	return m.startKubeSession(kubeSession{kctx: v.kctx.Name, ns: p.Namespace, pod: p.Name, logs: true, previous: true})
}

func (m *Model) kubeLogs(v *kubeView, p kube.Pod) tea.Cmd {
	if len(p.Containers) > 1 {
		m.modal = &kubeContainerModal{v: v, p: p, logs: true}
		return nil
	}
	return m.startKubeSession(kubeSession{kctx: v.kctx.Name, ns: p.Namespace, pod: p.Name, logs: true})
}

func (k kubeSession) tabName() string {
	switch {
	case k.term:
		return k.kctx
	case k.forward != "":
		return fmt.Sprintf("⇄ %s:%d", k.pod, k.local)
	case k.edit != "":
		return "edit " + k.edit
	}
	name := k.pod
	if k.container != "" {
		name += "/" + k.container
	}
	switch {
	case k.selector != "":
		return "logs " + k.selLabel
	case k.previous:
		return "logs anteriores " + name
	case k.logs:
		return "logs " + name
	}
	return name
}

// same diz se as duas abas mostram a mesma coisa (pra não abrir duas iguais).
func (k kubeSession) same(o kubeSession) bool {
	return k.kctx == o.kctx && k.ns == o.ns && k.pod == o.pod && k.logs == o.logs && k.edit == o.edit &&
		k.container == o.container && k.previous == o.previous && k.selector == o.selector &&
		k.forward == o.forward && k.local == o.local && k.remote == o.remote
}

// startKubeSession abre o shell ou os logs numa aba nova (ou vai pra aba que já mostra isso).
func (m *Model) startKubeSession(k kubeSession) tea.Cmd {
	for i, s := range m.sessions {
		if x, ok := m.kubeSess[s]; ok && !x.term && x.same(k) {
			if done, _ := s.Exited(); !done {
				m.tab = i + 1
				return nil
			}
		}
	}
	s, err := m.spawnKube(k)
	if err != nil {
		m.say(err.Error(), true)
		return nil
	}
	m.sessions = append(m.sessions, s)
	m.tab = len(m.sessions)
	m.toast = ""
	return listen(s)
}

func (m *Model) spawnKube(k kubeSession) (*session.Session, error) {
	var c *exec.Cmd
	switch {
	case k.term:
		var err error
		if c, k.kubeconfig, err = clusterShell(k.kctx); err != nil {
			return nil, err
		}
	case k.forward != "":
		c = kube.PortForwardCmd(k.kctx, k.ns, k.forward, k.local, k.remote)
	case k.edit != "":
		kind, name, _ := strings.Cut(k.edit, "/")
		c = kube.EditCmd(k.kctx, k.ns, kind, name)
	case k.logs:
		if k.selector != "" {
			c = kube.LogsSelectorCmd(k.kctx, k.ns, k.selector)
		} else {
			c = kube.LogsCmd(k.kctx, k.ns, k.pod, k.container, k.previous)
		}
	default:
		c = kube.ShellCmd(k.kctx, k.ns, k.pod, k.container)
	}
	cols, rows := m.termSize()
	s, err := session.Start(k.tabName(), c, cols, rows)
	if err != nil {
		if k.kubeconfig != "" {
			os.Remove(k.kubeconfig)
		}
		return nil, err
	}
	kk := k
	m.kubeSess[s] = &kk
	return s, nil
}

// reconnectKube abre de novo o shell/logs de uma aba encerrada, na mesma aba.
func (m *Model) reconnectKube(i int, k *kubeSession) tea.Cmd {
	old := m.sessions[i-1]
	s, err := m.spawnKube(*k)
	if err != nil {
		m.say(err.Error(), true)
		return nil
	}
	v := m.kubeVis[old]
	if v != nil {
		delete(m.kubeVis, old) // a visualização segue com a aba nova
		m.kubeVis[s] = v
	}
	m.forgetKube(old)
	if v != nil {
		v.closed = false
	}
	m.sessions[i-1] = s
	m.toast = ""
	return listen(s)
}

// kubeSessionHeader é a barra de título de uma aba de shell/logs de pod.
func (m Model) kubeSessionHeader(s *session.Session, k *kubeSession, cols int) string {
	bg := lipgloss.NewStyle().Background(cSel)
	var parts []string
	toggle := ""
	if k.term {
		v := m.kubeVis[s]
		toggle = kubeToggle(v != nil && v.on)
		cols -= lipgloss.Width(toggle)
		parts = []string{bg.Foreground(cAcc).Render(" "+kubeGlyph) + bg.Foreground(cAcc).Bold(true).Render(" "+k.kctx)}
		if v != nil {
			if srv := strings.TrimPrefix(v.kctx.Server, "https://"); srv != "" {
				parts = append(parts, bg.Foreground(cFg).Render(srv))
			}
		}
		parts = append(parts, bg.Foreground(cDim).Render("kubectl neste cluster"))
	} else {
		parts = []string{
			bg.Foreground(cAcc).Render(" "+kubeGlyph) + bg.Foreground(cAcc).Bold(true).Render(" "+k.pod),
			bg.Foreground(cFg).Render(k.label() + containerLabel(k.container)),
			bg.Foreground(cDim).Render("ns " + k.ns),
			bg.Foreground(cDim).Render(k.kctx),
		}
	}
	if done, _ := s.Exited(); done {
		end := "encerrado"
		if k.logs {
			end = "logs pararam"
		}
		parts = append(parts, bg.Foreground(cErr).Render(end))
	}
	sep := bg.Foreground(cFaint).Render("  ·  ")
	line := strings.Join(parts, sep)
	line = lipgloss.NewStyle().MaxWidth(cols).Render(line)
	if w := lipgloss.Width(line); w < cols {
		line += bg.Render(strings.Repeat(" ", cols-w))
	}
	return line + toggle
}

// kubeToggle é o Terminal | Visual da ponta direita do título (clicável, ou alt+v).
func kubeToggle(visual bool) string {
	bg := lipgloss.NewStyle().Background(cSel)
	seg := func(id, label string, on bool) string {
		if on {
			return zone.Mark(id, lipgloss.NewStyle().Background(cAcc).Foreground(cDark).Bold(true).Render(label))
		}
		return zone.Mark(id, bg.Foreground(cDim).Render(label))
	}
	return seg("sess:term", " Terminal ", !visual) + seg("sess:visual", " Visual ", visual) + bg.Render(" ")
}

// clusterShell abre o shell da pessoa com o kubectl apontando pro cluster:
// um kubeconfig provisório que só diz o contexto atual vai na frente do
// kubeconfig de sempre. O arquivo de verdade não muda, e trocar de contexto
// dentro dessa aba não afeta os outros terminais.
func clusterShell(kctx string) (*exec.Cmd, string, error) {
	f, err := os.CreateTemp("", "mtsh-kube-*.yaml")
	if err != nil {
		return nil, "", fmt.Errorf("não deu pra preparar o terminal do cluster: %w", err)
	}
	name, _ := json.Marshal(kctx) // texto entre aspas também é YAML válido
	_, err = fmt.Fprintf(f, "apiVersion: v1\nkind: Config\ncurrent-context: %s\n", name)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return nil, "", err
	}
	orig := os.Getenv("KUBECONFIG")
	if orig == "" {
		orig = config.ExpandHome("~/.kube/config")
	}
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/sh"
		if _, err := exec.LookPath("bash"); err == nil {
			sh = "bash"
		}
	}
	c := exec.Command(sh)
	c.Env = append(os.Environ(), "KUBECONFIG="+f.Name()+string(os.PathListSeparator)+orig, "MTSH_KUBE_CONTEXT="+kctx)
	if home, err := os.UserHomeDir(); err == nil {
		c.Dir = home
	}
	return c, f.Name(), nil
}

// askKubeEdit confirma antes de abrir o kubectl edit: é a única ação que muda o cluster.
func (m *Model) askKubeEdit(v *kubeView, kind, ns, name string) {
	where := "no cluster " + v.kctx.Name
	if ns != "" {
		where = "(ns " + ns + ") " + where
	}
	m.modal = &confirmModal{
		title: "Editar no cluster", okLabel: "Editar", focusOK: true,
		text: "Editar " + kind + "/" + name + " " + where + "?\n\n" +
			"Abre o YAML no " + kube.Editor() + ". A mudança vale no cluster assim que você " +
			"salvar e fechar; fechar sem salvar não muda nada.",
		onOK: func(m *Model) tea.Cmd {
			return m.startKubeSession(kubeSession{kctx: v.kctx.Name, ns: ns, pod: name, edit: kind + "/" + name})
		},
	}
}

// lastLine é a última linha com texto na tela de uma aba de terminal.
func lastLine(s *session.Session) string {
	lines := s.Lines(false)
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(ansi.Strip(lines[i])); t != "" {
			return t
		}
	}
	return ""
}

// onKubeSessionExit: sair do shell (exit) fecha a aba, como no SSH. Logs que
// param (pod reiniciou, foi apagado) e erros deixam a aba aberta com o motivo.
func (m *Model) onKubeSessionExit(i int, s *session.Session, k *kubeSession) {
	code := s.ExitCode()
	switch {
	case k.edit != "" && code == 0:
		// o kubectl diz como foi ("… edited" ou "Edit cancelled, no changes made")
		res := lastLine(s)
		m.closeTab(i)
		if strings.Contains(res, "no changes") || strings.Contains(res, "cancel") {
			m.say(k.edit+": nada mudou", false)
		} else {
			m.say(k.edit+": alterado no cluster ("+res+")", false)
		}
	case k.edit != "":
		m.say(k.edit+": não aplicou · veja o erro na aba · x fecha", true)
	case k.term && code == 0:
		m.closeTab(i)
		m.say("terminal do cluster "+k.kctx+" encerrado", false)
	case k.term:
		m.say(fmt.Sprintf("terminal do cluster %s encerrado (código %d) · enter abre de novo", k.kctx, code), true)
	case !k.logs && code == 0:
		m.closeTab(i)
		m.say("shell em "+k.pod+" encerrado", false)
	case k.forward != "":
		m.say(fmt.Sprintf("o túnel pra %s não abriu (código %d) · veja o erro na aba · enter tenta de novo", k.forward, code), true)
	case k.previous:
		m.say("fim dos logs anteriores de "+k.pod+" · / busca", code != 0)
	case k.logs:
		m.say("os logs de "+k.tabName()[5:]+" pararam · enter abre de novo", code != 0)
	default:
		m.say(fmt.Sprintf("shell em %s encerrado (código %d) · enter abre de novo", k.pod, code), true)
	}
}

func containerLabel(c string) string {
	if c == "" {
		return ""
	}
	return " · container " + c
}

// kubeLogsKey trata as teclas da busca numa aba de logs. Nos logs o teclado não
// vai pra lugar nenhum, então / n N ficam livres pra isso.
func (m *Model) kubeLogsKey(s *session.Session, k *kubeSession, msg tea.KeyMsg) (tea.Cmd, bool) {
	key := msg.String()
	if k.finding {
		switch {
		case key == "esc":
			k.finding, k.find, k.findMiss = false, "", false
			s.EndFind()
		case key == "enter":
			k.finding = false
			k.findMiss = !s.Find(k.find, true, false)
		case key == "backspace":
			if r := []rune(k.find); len(r) > 0 {
				k.find = string(r[:len(r)-1])
			}
		case msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace:
			k.find += string(msg.Runes)
		}
		return nil, true
	}
	switch {
	case msg.Type == tea.KeyRunes && len(msg.Runes) > 0 && msg.Runes[0] == '/' && !msg.Paste:
		k.finding, k.findMiss = true, false
		k.find = string(msg.Runes[1:])
		return nil, true
	case key == "n" && k.find != "":
		k.findMiss = !s.Find(k.find, true, true)
		return nil, true
	case key == "N" && k.find != "":
		k.findMiss = !s.Find(k.find, false, true)
		return nil, true
	case key == "esc" && k.find != "":
		k.find, k.findMiss = "", false
		s.EndFind()
		s.ScrollToBottom()
		return nil, true
	}
	return nil, false
}

// kubeLogsBar é a linha de baixo da aba de logs durante a busca ("" = nenhuma).
func kubeLogsBar(k *kubeSession, cols int) string {
	var text string
	switch {
	case k.finding:
		text = " / " + k.find + "▌   enter busca · esc cancela"
	case k.find != "" && k.findMiss:
		text = " não achei \"" + k.find + "\" · n/N procuram de novo · esc sai da busca"
	case k.find != "":
		text = " busca: " + k.find + "   n anterior · N seguinte · / nova busca · esc sai"
	default:
		return ""
	}
	return lipgloss.NewStyle().Background(cAcc).Foreground(cDark).Bold(true).Width(cols).Render(runewidth.Truncate(text, cols, "…"))
}
