package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"mtsh/internal/config"
	"mtsh/internal/importer"
)

func TestImportBrowse(t *testing.T) {
	d := t.TempDir()
	os.Mkdir(filepath.Join(d, "sub"), 0o755)
	os.WriteFile(filepath.Join(d, "a.mxtsessions"), nil, 0o644)
	os.WriteFile(filepath.Join(d, "b.json"), nil, 0o644)

	im := newImportModal()
	im.path.SetValue(d + "/")
	im.browse()
	names := func() (out []string) {
		for _, e := range im.entries {
			out = append(out, e.name)
		}
		return
	}
	if got := names(); len(got) != 4 || got[0] != ".." || got[1] != "sub" {
		t.Fatalf("lista = %v, quer .. e a pasta primeiro", got)
	}
	im.path.SetValue(d + "/A")
	im.browse()
	if got := names(); len(got) != 1 || got[0] != "a.mxtsessions" {
		t.Fatalf("filtro = %v", got)
	}
	im.path.SetValue(d + "/")
	im.browse()
	im.open(nil, 1) // entra em sub
	if im.path.Value() != d+"/sub/" {
		t.Fatalf("depois de abrir sub: %q", im.path.Value())
	}
	im.open(nil, 0) // ..
	if im.path.Value() != d+"/" {
		t.Fatalf("depois de ..: %q", im.path.Value())
	}
}

// importar estando em Bancos (com a seção SSH fechada) leva pros servidores importados
func TestImportarVaiPraSecaoSSH(t *testing.T) {
	m := dbTestModel(t)
	m.open[secKey(config.SecSSH)] = false
	m.setSec(config.SecDB)
	m.ctx = "Produção"
	added, _, err := m.importItems([]importer.Item{{Host: config.Host{Name: "novo", Host: "192.0.2.7", Folder: "Clientes/X"}}})
	if err != nil || added != 1 {
		t.Fatalf("importar: %d %v", added, err)
	}
	if m.sec() != config.SecSSH || m.ctx != "" || !m.open[secKey(config.SecSSH)] {
		t.Fatalf("devia mostrar a seção SSH aberta: sec=%q ctx=%q", m.sec(), m.ctx)
	}
	// a pasta importada aparece aberta no menu, com o servidor dentro
	found := false
	for _, r := range m.treeRows() {
		if r.kind == rowHost && r.host.Name == "novo" {
			found = true
		}
	}
	if !found || !slices.Contains(m.cfg.Folders, "Clientes/X") {
		t.Fatalf("servidor importado não aparece no menu (pastas %v)", m.cfg.Folders)
	}
}
