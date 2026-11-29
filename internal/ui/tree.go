package ui

import "mtsh/internal/config"

type rowKind int

const (
	rowImport  rowKind = iota
	rowSection         // SSH, Bancos, Clusters: abre/fecha e mostra tudo da seção
	rowFolder          // pasta de uma seção
	rowHost            // servidor
	rowDB              // banco (index em cfg.Databases)
	rowCluster         // cluster (index em m.kubeCtxs)
)

// treeRow é uma linha da árvore da barra lateral.
type treeRow struct {
	kind  rowKind
	sec   string      // seção da linha (config.SecSSH, SecDB, SecKube)
	path  string      // pasta (rowFolder)
	host  config.Host // rowHost
	index int         // rowDB, rowCluster
	depth int
	root  bool // item solto na seção (fora de pasta)
}

// treeRows monta a árvore: "Importar" e as seções; dentro de cada seção aberta,
// as pastas (com subpastas e o que está dentro, quando abertas) e por fim o
// que está fora de pasta.
func (m *Model) treeRows() []treeRow {
	rows := []treeRow{{kind: rowImport}}
	for _, s := range sections {
		sec := s.sec
		rows = append(rows, treeRow{kind: rowSection, sec: sec})
		if !m.open[secKey(sec)] {
			continue
		}
		var walk func(path string, depth int)
		walk = func(path string, depth int) {
			for _, f := range m.cfg.ChildrenOf(sec, path) {
				rows = append(rows, treeRow{kind: rowFolder, sec: sec, path: f, depth: depth})
				if m.open[config.FolderKey(sec, f)] {
					walk(f, depth+1)
					rows = append(rows, m.itemRows(sec, f, depth+1, false)...)
				}
			}
		}
		walk("", 1)
		rows = append(rows, m.itemRows(sec, "", 1, true)...)
	}
	return rows
}

// itemRows são as linhas do que está direto na pasta (servidores, bancos ou clusters).
func (m *Model) itemRows(sec, folder string, depth int, root bool) []treeRow {
	var rows []treeRow
	switch sec {
	case config.SecDB:
		for i, d := range m.cfg.Databases {
			if d.Folder == folder {
				rows = append(rows, treeRow{kind: rowDB, sec: sec, index: i, depth: depth, root: root})
			}
		}
	case config.SecKube:
		for i, c := range m.kubeCtxs {
			if m.cfg.KubeFolder(c.Name) == folder {
				rows = append(rows, treeRow{kind: rowCluster, sec: sec, index: i, depth: depth, root: root})
			}
		}
	default:
		for _, h := range m.cfg.HostsIn(folder) {
			rows = append(rows, treeRow{kind: rowHost, sec: sec, host: h, depth: depth, root: root})
		}
	}
	return rows
}

// folderOf é a pasta de uma linha (a própria pasta, ou onde o item está).
func (m *Model) folderOf(r treeRow) string {
	switch r.kind {
	case rowFolder:
		return r.path
	case rowHost:
		return r.host.Folder
	case rowDB:
		return m.cfg.Databases[r.index].Folder
	case rowCluster:
		return m.cfg.KubeFolder(m.kubeCtxs[r.index].Name)
	}
	return ""
}
