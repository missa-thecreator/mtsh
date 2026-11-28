package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"
	"github.com/mattn/go-runewidth"
)

// Janelas da aba de banco: o valor inteiro de uma célula (também usada pro
// describe/YAML do cluster) e a senha pedida ao conectar.

// valueModal mostra o valor inteiro de uma célula (texto longo, JSON…).
type valueModal struct {
	title, text string
	null        bool
	off         int
	wide        bool // texto longo (describe): usa quase a tela toda

	onEdit func(m *Model) tea.Cmd // tecla e (YAML de um recurso do cluster); nil = não edita
}

// size é a largura do texto e quantas linhas aparecem de cada vez.
func (vm *valueModal) size(m *Model) (w, h int) {
	if !vm.wide {
		return 70, 20
	}
	return max(70, min(m.mainW()-10, 130)), max(10, m.bodyH()-12)
}

func (vm *valueModal) lines(w int) []string {
	return strings.Split(lipgloss.NewStyle().Width(w).Render(strings.ReplaceAll(vm.text, "\t", "    ")), "\n")
}

func (vm *valueModal) update(m *Model, msg tea.Msg) (tea.Cmd, bool) {
	if mm, ok := isLeftClick(msg); ok {
		if clicked("m:close", mm) || clicked("m:ok", mm) {
			return nil, true
		}
		return nil, false
	}
	w, h := vm.size(m)
	last := max(0, len(vm.lines(w))-h)
	if mm, ok := msg.(tea.MouseMsg); ok && mm.Action == tea.MouseActionPress {
		switch mm.Button {
		case tea.MouseButtonWheelUp:
			vm.off = max(0, vm.off-3)
		case tea.MouseButtonWheelDown:
			vm.off = min(last, vm.off+3)
		}
		return nil, false
	}
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil, false
	}
	switch k.String() {
	case "esc", "enter", "q":
		return nil, true
	case "y":
		return copyCmd(vm.text), true
	case "e":
		if vm.onEdit != nil {
			m.modal = nil
			return vm.onEdit(m), false // onEdit abre outra janela (a confirmação)
		}
	case "down", "j":
		vm.off = min(vm.off+1, last)
	case "up", "k":
		vm.off = max(0, vm.off-1)
	case "pgdown", " ":
		vm.off = min(vm.off+h, last)
	case "pgup":
		vm.off = max(0, vm.off-h)
	case "home", "g":
		vm.off = 0
	case "end", "G":
		vm.off = last
	}
	return nil, false
}

func (vm *valueModal) view(m *Model) string {
	w, h := vm.size(m)
	body := sFaint.Italic(true).Render("NULL")
	if !vm.null {
		ls := vm.lines(w)
		end := min(len(ls), vm.off+h)
		body = sFg.Render(strings.Join(ls[vm.off:end], "\n"))
		if len(ls) > h {
			body += "\n" + sFaint.Render(fmt.Sprintf("linhas %d–%d de %d · ↑↓ pgup/pgdn rolam", vm.off+1, end, len(ls)))
		}
	}
	hint := sFaint.Render("y copia · esc fecha")
	if vm.onEdit != nil {
		hint = sAcc.Render("e edita no cluster") + sFaint.Render(" · y copia · esc fecha")
	}
	btn := button("m:ok", " Fechar ", true, true)
	return dialog(vm.title, w+8, body+"\n\n"+hint+"\n"+lipgloss.PlaceHorizontal(w+2, lipgloss.Right, btn)+"\n")
}

// dbPassModal pede a senha do banco ao conectar, quando não está salva.
type dbPassModal struct {
	v        *dbView
	in       textinput.Model
	remember bool
	focus    int // 0 senha, 1 lembrar
}

func newDBPassModal(v *dbView) *dbPassModal {
	p := &dbPassModal{v: v, in: newInput("", 34)}
	p.in.EchoMode = textinput.EchoPassword
	p.in.EchoCharacter = '•'
	p.in.Focus()
	v.say("esperando a senha…", false)
	return p
}

func (p *dbPassModal) submit(m *Model) tea.Cmd {
	pass := p.in.Value()
	if p.remember {
		p.v.savePass = &pass
	}
	return m.dbConnectWith(p.v, pass)
}

func (p *dbPassModal) cancel() {
	p.v.say("sem senha, não conectou · r tenta de novo · x fecha a aba", true)
}

func (p *dbPassModal) update(m *Model, msg tea.Msg) (tea.Cmd, bool) {
	if mm, ok := isLeftClick(msg); ok {
		switch {
		case clicked("m:ok", mm):
			return p.submit(m), true
		case clicked("m:cancel", mm), clicked("m:close", mm):
			p.cancel()
			return nil, true
		case clicked("d:remember", mm):
			p.remember = !p.remember
		}
		return nil, false
	}
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "esc":
			p.cancel()
			return nil, true
		case "enter":
			return p.submit(m), true
		case "tab", "shift+tab", "up", "down":
			p.focus = 1 - p.focus
			if p.focus == 0 {
				p.in.Focus()
			} else {
				p.in.Blur()
			}
			return nil, false
		case " ":
			if p.focus == 1 {
				p.remember = !p.remember
				return nil, false
			}
		}
	}
	if p.focus != 0 {
		return nil, false
	}
	var cmd tea.Cmd
	p.in, cmd = p.in.Update(msg)
	return cmd, false
}

func (p *dbPassModal) view(m *Model) string {
	d := p.v.cfg
	where := d.Host
	if where == "" {
		where = "127.0.0.1"
	}
	if d.Via != "" {
		where += " (" + viaShort(d.Via) + ")"
	}
	box := "☐"
	if p.remember {
		box = "☑"
	}
	rem := lipgloss.NewStyle().Foreground(cDim).Render(box + " Lembrar a senha neste computador")
	if p.focus == 1 {
		rem = sAcc.Render(box + " Lembrar a senha neste computador")
	}
	rows := []string{
		sDim.Render("  " + runewidth.Truncate(d.User+"@"+where, 44, "…")),
		"",
		fieldRow("Senha", p.focus == 0, fieldBox(p.in.View(), p.in.Width)),
		"",
		"             " + zone.Mark("d:remember", rem),
		"",
		sFaint.Render("  enter conecta · tab marca lembrar · esc cancela"),
	}
	btns := button("m:cancel", " Cancelar ", false, false) + "  " + button("m:ok", " Conectar ", true, true)
	rows = append(rows, "", lipgloss.PlaceHorizontal(50, lipgloss.Right, btns), "")
	return dialog("Senha de "+d.Name, 56, strings.Join(rows, "\n"))
}
