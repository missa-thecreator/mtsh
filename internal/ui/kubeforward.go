package ui

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"
)

// Port-forward (tecla f num service ou pod): abre um túnel de uma porta do
// cluster pra uma porta do seu computador, numa aba própria.

// freeLocalPort acha uma porta livre no 127.0.0.1 a partir de want.
func freeLocalPort(want int) int {
	for p := want; p < want+100 && p < 65536; p++ {
		l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
		if err == nil {
			l.Close()
			return p
		}
	}
	return 0
}

// suggestLocal: a mesma porta do cluster, se for alta; as baixas (80, 443…)
// precisariam de root, então vão pra 10000 + a porta.
func suggestLocal(remote int) int {
	if remote < 1024 {
		return freeLocalPort(10000 + remote)
	}
	return freeLocalPort(remote)
}

type kubeForwardModal struct {
	v             *kubeView
	ns, target    string // target: svc/nome ou pod/nome
	name          string
	ports         []int
	remote, local textinput.Model
	localEdited   bool
	focus         int // 0 porta do cluster, 1 porta local, 2 botão
	err           string
}

func newKubeForwardModal(v *kubeView, ns, target, name string, ports []int) *kubeForwardModal {
	f := &kubeForwardModal{v: v, ns: ns, target: target, name: name, ports: ports,
		remote: newInput("ex: 5432", 8), local: newInput("", 8)}
	f.remote.CharLimit, f.local.CharLimit = 5, 5
	if len(ports) > 0 {
		f.remote.SetValue(strconv.Itoa(ports[0]))
		f.local.SetValue(strconv.Itoa(suggestLocal(ports[0])))
		f.setFocus(1)
	} else {
		f.setFocus(0)
	}
	return f
}

func (f *kubeForwardModal) setFocus(i int) {
	f.focus = (i + 3) % 3
	f.remote.Blur()
	f.local.Blur()
	switch f.focus {
	case 0:
		f.remote.Focus()
		f.remote.CursorEnd()
	case 1:
		f.local.Focus()
		f.local.CursorEnd()
	}
}

func portOf(in textinput.Model) int {
	n, err := strconv.Atoi(strings.TrimSpace(in.Value()))
	if err != nil || n < 1 || n > 65535 {
		return 0
	}
	return n
}

func (f *kubeForwardModal) submit(m *Model) (tea.Cmd, bool) {
	remote, local := portOf(f.remote), portOf(f.local)
	switch {
	case remote == 0:
		f.err = "porta do cluster inválida"
		f.setFocus(0)
		return nil, false
	case local == 0:
		f.err = "porta local inválida"
		f.setFocus(1)
		return nil, false
	case freeLocalPort(local) != local:
		f.err = fmt.Sprintf("a porta %d já está em uso no seu computador", local)
		f.setFocus(1)
		return nil, false
	}
	m.modal = nil
	return m.startKubeSession(kubeSession{kctx: f.v.kctx.Name, ns: f.ns, pod: f.name, forward: f.target,
		local: local, remote: remote}), true
}

// cyclePort troca a porta do cluster entre as conhecidas (◂ ▸).
func (f *kubeForwardModal) cyclePort(d int) {
	if len(f.ports) == 0 {
		return
	}
	i := 0
	cur := portOf(f.remote)
	for j, p := range f.ports {
		if p == cur {
			i = j
		}
	}
	p := f.ports[(i+d+len(f.ports))%len(f.ports)]
	f.remote.SetValue(strconv.Itoa(p))
	f.remote.CursorEnd()
	if !f.localEdited {
		f.local.SetValue(strconv.Itoa(suggestLocal(p)))
	}
}

func (f *kubeForwardModal) update(m *Model, msg tea.Msg) (tea.Cmd, bool) {
	if mm, ok := isLeftClick(msg); ok {
		switch {
		case clicked("m:ok", mm):
			return f.submit(m)
		case clicked("m:cancel", mm), clicked("m:close", mm):
			return nil, true
		case clicked("pf:remote", mm):
			f.setFocus(0)
		case clicked("pf:local", mm):
			f.setFocus(1)
		}
		return nil, false
	}
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil, false
	}
	f.err = ""
	switch k.String() {
	case "esc":
		return nil, true
	case "enter":
		return f.submit(m)
	case "tab", "down":
		f.setFocus(f.focus + 1)
		return nil, false
	case "shift+tab", "up":
		f.setFocus(f.focus - 1)
		return nil, false
	case "left", "right":
		if f.focus == 0 && len(f.ports) > 1 {
			d := 1
			if k.String() == "left" {
				d = -1
			}
			f.cyclePort(d)
			return nil, false
		}
	}
	var cmd tea.Cmd
	switch f.focus {
	case 0:
		before := f.remote.Value()
		f.remote, cmd = f.remote.Update(msg)
		if p := portOf(f.remote); p != 0 && f.remote.Value() != before && !f.localEdited {
			f.local.SetValue(strconv.Itoa(suggestLocal(p)))
		}
	case 1:
		before := f.local.Value()
		f.local, cmd = f.local.Update(msg)
		f.localEdited = f.localEdited || f.local.Value() != before
	}
	return cmd, false
}

func (f *kubeForwardModal) view(m *Model) string {
	known := "nenhuma declarada: digite a porta"
	if len(f.ports) > 0 {
		var ps []string
		for _, p := range f.ports {
			ps = append(ps, strconv.Itoa(p))
		}
		known = "conhecidas: " + strings.Join(ps, ", ")
		if len(f.ports) > 1 {
			known += " (◂ ▸ troca)"
		}
	}
	rows := []string{
		sDim.Render("  " + f.target + " · ns " + f.ns),
		"",
		fieldRow("No cluster", f.focus == 0, zone.Mark("pf:remote", fieldBox(f.remote.View(), 8))+sFaint.Render("  "+known)),
		fieldRow("No seu PC", f.focus == 1, zone.Mark("pf:local", fieldBox(f.local.View(), 8))+sFaint.Render("  127.0.0.1:porta")),
		"",
	}
	if f.err != "" {
		rows = append(rows, sErr.Render("  "+f.err))
	} else {
		rows = append(rows, sFaint.Render("  o túnel fica numa aba; fechar a aba fecha o túnel"))
	}
	btns := button("m:cancel", " Cancelar ", false, false) + "  " + button("m:ok", " Abrir túnel ", true, f.focus == 2)
	rows = append(rows, "", lipgloss.PlaceHorizontal(62, lipgloss.Right, btns), "")
	return dialog("Port-forward", 68, strings.Join(rows, "\n"))
}
