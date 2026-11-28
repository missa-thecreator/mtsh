package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"

	"mtsh/internal/config"
)

// Seções do menu: SSH (servidores), Bancos e Clusters, cada uma com as suas
// pastas. A área principal mostra a seção escolhida (m.dbMode / m.kubeMode),
// filtrada pela pasta m.ctx.

var sections = []struct{ sec, label string }{
	{config.SecSSH, "SSH"},
	{config.SecDB, "Bancos"},
	{config.SecKube, "Clusters"},
}

// secKey é a chave da seção em m.open e em Collapsed (aberta ou fechada no menu).
func secKey(sec string) string {
	if sec == config.SecSSH {
		return "@ssh"
	}
	return "@" + sec
}

func secLabel(sec string) string {
	for _, s := range sections {
		if s.sec == sec {
			return s.label
		}
	}
	return sec
}

// sec é a seção que a área principal mostra.
func (m *Model) sec() string {
	switch {
	case m.dbMode:
		return config.SecDB
	case m.kubeMode:
		return config.SecKube
	}
	return config.SecSSH
}

// setSec troca a seção da área principal (volta pro começo dos cards se mudou).
func (m *Model) setSec(sec string) {
	if sec != m.sec() {
		m.cardSel, m.gridOff = 0, 0
	}
	m.dbMode, m.kubeMode = sec == config.SecDB, sec == config.SecKube
}

// inFolder diz se algo na pasta folder aparece quando a pasta ctx está escolhida
// (ctx vazio = a seção toda).
func inFolder(folder, ctx string) bool {
	return ctx == "" || folder == ctx || strings.HasPrefix(folder, ctx+"/")
}

// dbCards são os bancos mostrados (índices em cfg.Databases), na pasta escolhida.
func (m *Model) dbCards() []int {
	var out []int
	for i, d := range m.cfg.Databases {
		if inFolder(d.Folder, m.ctx) {
			out = append(out, i)
		}
	}
	return out
}

// kubeCards são os clusters mostrados (índices em m.kubeCtxs), na pasta escolhida.
func (m *Model) kubeCards() []int {
	var out []int
	for i, c := range m.kubeCtxs {
		if inFolder(m.cfg.KubeFolder(c.Name), m.ctx) {
			out = append(out, i)
		}
	}
	return out
}

// countIn conta o que está na pasta p da seção (com as subpastas; p vazio = tudo).
func (m *Model) countIn(sec, p string) int {
	n := 0
	switch sec {
	case config.SecDB:
		for _, d := range m.cfg.Databases {
			if inFolder(d.Folder, p) {
				n++
			}
		}
	case config.SecKube:
		for _, c := range m.kubeCtxs {
			if inFolder(m.cfg.KubeFolder(c.Name), p) {
				n++
			}
		}
	default:
		if p == "" {
			return len(m.cfg.Hosts)
		}
		return m.cfg.Count(p)
	}
	return n
}

// sectionHeading é o título da área principal: a seção e, se tiver uma pasta
// escolhida, o caminho dela (Bancos › Produção › Vendas).
func (m Model) sectionHeading(sec string) string {
	if m.ctx == "" {
		return sBold.Render(secLabel(sec))
	}
	title := sDim.Render(secLabel(sec) + " › ")
	if p := config.Parent(m.ctx); p != "" {
		title += sDim.Render(strings.ReplaceAll(p, "/", " › ") + " › ")
	}
	st := m.cfg.StyleOf(sec, m.ctx)
	return title + folderTitle(st.Icon, st.Color, config.Base(m.ctx))
}

// headerLine junta o título e os botões da área principal; com uma pasta
// escolhida, aparece também o botão de editar a pasta.
func (m Model) headerLine(title, btn string, w int) string {
	if m.ctx != "" && m.query == "" {
		btn = zone.Mark("act:editfolder", sBtnGhost.Render(" Editar pasta ")) + " " + btn
	}
	gap := max(1, w-lipgloss.Width(title)-lipgloss.Width(btn))
	return title + strings.Repeat(" ", gap) + btn
}

// showItem mostra o banco (rowDB) ou cluster (rowCluster) de índice index:
// abre a seção e a pasta dele, escolhe o card e seleciona a linha no menu.
func (m *Model) showItem(kind rowKind, index int) {
	if index < 0 {
		return
	}
	sec, folder := config.SecDB, ""
	if kind == rowCluster {
		sec, folder = config.SecKube, m.cfg.KubeFolder(m.kubeCtxs[index].Name)
	} else {
		folder = m.cfg.Databases[index].Folder
	}
	m.setSec(sec)
	m.ctx = folder
	m.open[secKey(sec)] = true
	for p := folder; p != ""; p = config.Parent(p) {
		m.open[config.FolderKey(sec, p)] = true
	}
	cards := m.dbCards()
	if kind == rowCluster {
		cards = m.kubeCards()
	}
	for i, idx := range cards {
		if idx == index {
			m.cardSel = i
		}
	}
	for i, r := range m.treeRows() {
		if r.kind == kind && r.index == index {
			m.sideSel = i
		}
	}
}
