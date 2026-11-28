package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"
	"github.com/mattn/go-runewidth"

	"mtsh/internal/config"
	"mtsh/internal/dbconn"
)

// Cadastro de banco (janela Novo/Editar banco).

var dbEngines = []string{dbconn.MySQL, dbconn.Postgres}

func engineLabel(e string) string {
	if e == dbconn.Postgres {
		return "PostgreSQL"
	}
	return "MySQL / MariaDB"
}

func engineShort(e string) string {
	if e == dbconn.Postgres {
		return "postgres"
	}
	return "mysql"
}

type dbForm struct {
	orig                             int // índice em Databases; -1 = novo
	name, host, port, user, pass, db textinput.Model
	engine, via                      string
	vias                             []string // "" (direto) + servidores
	focus                            int      // 0 nome, 1 tipo, 2 acesso, 3 host, 4 porta, 5 usuário, 6 senha, 7 base, 8 pasta, 9 cancelar, 10 salvar
	folder                           string   // pasta na seção Bancos
	folders                          []string // "" (raiz) + pastas de bancos
	err                              string
}

const dbFormFields = 11

// newDBForm abre o cadastro do banco i (-1 = novo, nascendo na pasta folder).
func newDBForm(m *Model, i int, folder string) *dbForm {
	f := &dbForm{orig: i, engine: dbconn.MySQL, vias: []string{""},
		name: newInput("produção", 34), host: newInput("127.0.0.1", 34), port: newInput("3306", 8),
		user: newInput("root", 34), pass: newInput("(vazio: pergunta ao conectar)", 34), db: newInput("(opcional)", 34)}
	for _, h := range m.cfg.Hosts {
		f.vias = append(f.vias, h.Name)
	}
	for _, c := range m.kubeCtxs {
		f.vias = append(f.vias, config.KubeVia+c.Name)
	}
	f.pass.EchoMode = textinput.EchoPassword
	f.pass.EchoCharacter = '•'
	f.folders = append([]string{""}, m.cfg.DBFolders...)
	f.folder = folder
	if i >= 0 {
		d := m.cfg.Databases[i]
		f.engine, f.via, f.folder = d.Engine, d.Via, d.Folder
		if !slices.Contains(f.vias, d.Via) {
			f.vias = append(f.vias, d.Via) // cluster que não está no kubeconfig agora
		}
		f.name.SetValue(d.Name)
		f.host.SetValue(d.Host)
		if d.Port != 0 {
			f.port.SetValue(strconv.Itoa(d.Port))
		}
		f.user.SetValue(d.User)
		f.db.SetValue(d.DB)
		if m.vault.Has(config.DBVaultKey(d.Name)) {
			f.pass.Placeholder = "(salva; vazio mantém)"
		}
	}
	f.setEngine(f.engine)
	f.setFocus(0)
	return f
}

func (f *dbForm) inputs() []*textinput.Model {
	return []*textinput.Model{&f.name, nil, nil, &f.host, &f.port, &f.user, &f.pass, &f.db}
}

func (f *dbForm) setFocus(i int) {
	f.focus = (i%dbFormFields + dbFormFields) % dbFormFields
	for j, in := range f.inputs() {
		if in == nil {
			continue
		}
		if j == f.focus {
			in.Focus()
		} else {
			in.Blur()
		}
	}
}

func (f *dbForm) setEngine(e string) {
	f.engine = e
	f.port.Placeholder = strconv.Itoa(dbconn.DefaultPort(e))
	f.user.Placeholder = "root"
	if e == dbconn.Postgres {
		f.user.Placeholder = "postgres"
	}
}

func viaLabel(via string) string {
	if via == "" {
		return "Direto (do seu computador)"
	}
	if kctx, ok := strings.CutPrefix(via, config.KubeVia); ok {
		return "via cluster " + kctx
	}
	return "via " + via
}

// viaShort é o acesso em poucas palavras (card e título da aba).
func viaShort(via string) string {
	if kctx, ok := strings.CutPrefix(via, config.KubeVia); ok {
		return "cluster " + kctx
	}
	return "via " + via
}

func (f *dbForm) update(m *Model, msg tea.Msg) (tea.Cmd, bool) {
	if mm, ok := isLeftClick(msg); ok {
		switch {
		case clicked("m:close", mm), clicked("m:cancel", mm):
			return nil, true
		case clicked("m:ok", mm):
			return nil, f.save(m)
		case clicked("d:engine", mm):
			f.setFocus(1)
			f.setEngine(cycle(dbEngines, f.engine, 1))
		case clicked("d:via", mm):
			f.setFocus(2)
			f.via = cycle(f.vias, f.via, 1)
		case clicked("d:folder", mm):
			f.setFocus(8)
			f.folder = cycle(f.folders, f.folder, 1)
		}
		for j := range f.inputs() {
			if clicked(fmt.Sprintf("d:%d", j), mm) {
				f.setFocus(j)
			}
		}
		return nil, false
	}
	if k, ok := msg.(tea.KeyMsg); ok {
		f.err = ""
		switch k.String() {
		case "esc":
			return nil, true
		case "enter":
			if f.focus == 9 {
				return nil, true
			}
			return nil, f.save(m)
		case "tab", "down":
			f.setFocus(f.focus + 1)
			return nil, false
		case "shift+tab", "up":
			f.setFocus(f.focus - 1)
			return nil, false
		case "left", "right":
			d := 1
			if k.String() == "left" {
				d = -1
			}
			switch {
			case f.focus == 1:
				f.setEngine(cycle(dbEngines, f.engine, d))
				return nil, false
			case f.focus == 2:
				f.via = cycle(f.vias, f.via, d)
				return nil, false
			case f.focus == 8:
				f.folder = cycle(f.folders, f.folder, d)
				return nil, false
			case f.focus >= 9:
				f.setFocus(19 - f.focus)
				return nil, false
			}
		}
	}
	if f.focus < len(f.inputs()) && f.inputs()[f.focus] != nil {
		in := f.inputs()[f.focus]
		var cmd tea.Cmd
		*in, cmd = in.Update(msg)
		return cmd, false
	}
	return nil, false
}

func (f *dbForm) save(m *Model) bool {
	name := strings.TrimSpace(f.name.Value())
	if name == "" {
		f.err = "Dê um nome pro banco."
		f.setFocus(0)
		return false
	}
	port := 0
	if p := strings.TrimSpace(f.port.Value()); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			f.err = "Porta inválida."
			f.setFocus(4)
			return false
		}
		port = n
	}
	dbs := append([]config.Database{}, m.cfg.Databases...)
	for j, d := range dbs {
		if d.Name == name && j != f.orig {
			f.err = "Já existe um banco com esse nome."
			f.setFocus(0)
			return false
		}
	}
	user := strings.TrimSpace(f.user.Value())
	if user == "" {
		user = f.user.Placeholder
	}
	if strings.HasPrefix(f.via, config.KubeVia) && !strings.Contains(strings.TrimSpace(f.host.Value()), "/") {
		f.err = "Via cluster, o Host é namespace/service (ex: banco/postgres)."
		f.setFocus(3)
		return false
	}
	d := config.Database{Name: name, Via: f.via, Engine: f.engine, Host: strings.TrimSpace(f.host.Value()), Port: port,
		User: user, DB: strings.TrimSpace(f.db.Value()), Folder: f.folder}
	oldName := ""
	if f.orig >= 0 {
		oldName = dbs[f.orig].Name
		dbs[f.orig] = d
	} else {
		dbs = append(dbs, d)
	}
	prev := m.cfg.Databases
	m.cfg.Databases = dbs
	if !m.persist() {
		m.cfg.Databases = prev
		f.err = "Não deu pra salvar a config."
		return false
	}
	if oldName != "" && oldName != name {
		m.vault.Rename(config.DBVaultKey(oldName), config.DBVaultKey(name))
	}
	if p := f.pass.Value(); p != "" {
		if err := m.vault.Set(config.DBVaultKey(name), p); err != nil {
			f.err = "Banco salvo, mas a senha não: " + err.Error()
			return false
		}
	}
	m.showItem(rowDB, m.dbIndex(name))
	m.say("✓ "+name+" salvo · enter conecta", false)
	return true
}

func (f *dbForm) view(m *Model) string {
	in := func(j int, ti textinput.Model) string {
		return zone.Mark(fmt.Sprintf("d:%d", j), fieldBox(ti.View(), ti.Width))
	}
	hostHint := "como o servidor enxerga o banco (vazio = 127.0.0.1)"
	switch {
	case f.via == "":
		hostHint = "endereço do banco visto do seu computador"
	case strings.HasPrefix(f.via, config.KubeVia):
		hostHint = "namespace/service do banco no cluster (ex: banco/postgres)"
	}
	rows := []string{
		fieldRow("Nome", f.focus == 0, in(0, f.name)),
		fieldRow("Tipo", f.focus == 1, zone.Mark("d:engine", fieldBox(selectLabel(engineLabel(f.engine), 34), 34))),
		fieldRow("Acesso", f.focus == 2, zone.Mark("d:via", fieldBox(selectLabel(runewidth.Truncate(viaLabel(f.via), 30, "…"), 34), 34))),
		sFaint.Render("             via servidor: túnel SSH · via cluster: port-forward"),
		fieldRow("Host", f.focus == 3, in(3, f.host)),
		sFaint.Render("             " + hostHint),
		fieldRow("Porta", f.focus == 4, in(4, f.port)),
		fieldRow("Usuário", f.focus == 5, in(5, f.user)),
		fieldRow("Senha", f.focus == 6, in(6, f.pass)),
		fieldRow("Base", f.focus == 7, in(7, f.db)),
		fieldRow("Pasta", f.focus == 8, zone.Mark("d:folder", fieldBox(selectLabel(runewidth.Truncate(folderLabel(f.folder), 30, "…"), 34), 34))),
		"",
	}
	if f.err != "" {
		rows = append(rows, sErr.Render("  "+f.err))
	} else {
		rows = append(rows, sFaint.Render("  ◂ ▸ troca o tipo e o acesso · tab próximo campo · enter salva"))
	}
	btns := button("m:cancel", " Cancelar ", false, f.focus == 9) + "  " + button("m:ok", " Salvar ", true, f.focus == 10)
	rows = append(rows, "", lipgloss.PlaceHorizontal(58, lipgloss.Right, btns), "")
	title := "Novo banco"
	if f.orig >= 0 {
		title = "Editar banco"
	}
	return dialog(title, 64, strings.Join(rows, "\n"))
}
