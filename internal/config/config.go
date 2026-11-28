package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Host é um servidor cadastrado.
type Host struct {
	Name   string   `yaml:"name"`
	Folder string   `yaml:"folder,omitempty"` // caminho tipo "Trabalho/Produção"; vazio = raiz
	Host   string   `yaml:"host"`
	User   string   `yaml:"user,omitempty"`
	Port   int      `yaml:"port,omitempty"`
	Auth   string   `yaml:"auth,omitempty"` // password | key | auto
	Key    string   `yaml:"key,omitempty"`  // caminho da chave privada
	Tags   []string `yaml:"tags,omitempty"`

	// detectados ao conectar (ver internal/osinfo)
	OS     string `yaml:"os,omitempty"`      // ubuntu, debian, alpine…
	OSLike string `yaml:"os_like,omitempty"` // família, ex: debian
	OSName string `yaml:"os_name,omitempty"` // ex: "Ubuntu 24.04"

}

// Database é um banco cadastrado. Com Via, o mtsh chega nele por um túnel na
// conexão SSH desse servidor, ou (Via "kube:<contexto>") por um port-forward
// do kubectl até um service do cluster; sem Via, conecta direto do seu
// computador. A senha fica no cofre (ver DBVaultKey).
type Database struct {
	Name   string `yaml:"name"`
	Via    string `yaml:"via,omitempty"`  // nome do servidor, ou kube:<contexto>; vazio = direto
	Engine string `yaml:"engine"`         // mysql (vale pro MariaDB) | postgres
	Host   string `yaml:"host,omitempty"` // como o servidor (ou você, se direto) enxerga o banco; vazio = 127.0.0.1. Via cluster: namespace/service
	Port   int    `yaml:"port,omitempty"` // vazio = padrão do tipo
	User   string `yaml:"user,omitempty"`
	DB     string `yaml:"database,omitempty"` // base inicial
	Folder string `yaml:"folder,omitempty"`   // pasta na seção Bancos; vazio = raiz
}

// KubeVia é o prefixo do Via de um banco que fica num cluster Kubernetes.
const KubeVia = "kube:"

// KubeContext devolve o contexto do cluster, se o banco for via cluster.
func (d Database) KubeContext() (string, bool) { return strings.CutPrefix(d.Via, KubeVia) }

// KubeService devolve o namespace e o service do banco via cluster
// (Host "ns/service"; sem namespace, "default").
func (d Database) KubeService() (ns, svc string) {
	ns, svc, ok := strings.Cut(strings.TrimSpace(d.Host), "/")
	if !ok {
		return "default", ns
	}
	return ns, svc
}

// DBVaultKey é o nome da senha do banco no cofre.
func DBVaultKey(db string) string { return "db:" + db }

const (
	AuthPassword = "password"
	AuthKey      = "key"
	AuthAuto     = "auto"
)

// AuthType devolve o tipo de acesso, deduzindo dos campos em configs antigas.
func (h Host) AuthType() string {
	switch {
	case h.Auth != "":
		return h.Auth
	case h.Key != "":
		return AuthKey
	}
	return AuthAuto
}

// KeysDir é onde ficam as chaves coladas pelo mtsh.
func KeysDir(cfgPath string) string { return filepath.Join(filepath.Dir(cfgPath), "keys") }

// PasswordsPath é o arquivo das senhas salvas (permissão 600).
func PasswordsPath(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), "passwords.json")
}

// Target devolve "user@host" (ou só "host").
func (h Host) Target() string {
	if h.User != "" {
		return h.User + "@" + h.Host
	}
	return h.Host
}

// SSHArgs monta os argumentos para o binário ssh.
func (h Host) SSHArgs() []string {
	var args []string
	if h.Port != 0 && h.Port != 22 {
		args = append(args, "-p", strconv.Itoa(h.Port))
	}
	if h.AuthType() == AuthKey && h.Key != "" {
		args = append(args, "-i", ExpandHome(h.Key), "-o", "IdentitiesOnly=yes")
	}
	if h.AuthType() == AuthPassword {
		args = append(args, "-o", "PreferredAuthentications=password,keyboard-interactive")
	}
	// "--": o alvo nunca vira opção do ssh (um host "-oProxyCommand=…" executaria comandos)
	return append(args, "--", h.Target())
}

// InFolder diz se o host está na pasta p ou em alguma subpasta dela.
// p vazio significa "todos".
func (h Host) InFolder(p string) bool {
	return p == "" || h.Folder == p || strings.HasPrefix(h.Folder, p+"/")
}

// FolderStyle é a aparência de uma pasta: ícone (emoji) e cor (nome da paleta).
type FolderStyle struct {
	Icon  string `yaml:"icon,omitempty"`
	Color string `yaml:"color,omitempty"`
}

type File struct {
	// SimpleIcons troca o logo das distros (precisa de Nerd Font no terminal)
	// por uma bolinha na cor da distro
	SimpleIcons bool `yaml:"simple_icons,omitempty"`

	Folders      []string               `yaml:"folders,omitempty"`
	FolderStyles map[string]FolderStyle `yaml:"folder_styles,omitempty"` // chave = caminho da pasta
	Collapsed    []string               `yaml:"collapsed,omitempty"`     // pastas fechadas na barra lateral
	SideWidth    int                    `yaml:"side_width,omitempty"`    // largura da barra lateral (0 = padrão)
	DBListWidth  int                    `yaml:"db_list_width,omitempty"` // largura da lista de tabelas nas abas de banco (0 = automática)
	Hosts        []Host                 `yaml:"hosts"`
	Databases    []Database             `yaml:"databases,omitempty"`

	// pastas das outras seções do menu (as de servidores são Folders)
	DBFolders    []string          `yaml:"db_folders,omitempty"`
	KubeFolders  []string          `yaml:"kube_folders,omitempty"`
	KubeFolderOf map[string]string `yaml:"kube_folder_of,omitempty"` // contexto do kubeconfig → pasta

	seen time.Time // data de modificação do arquivo quando foi lido/gravado (ver Save)
}

// ErrChanged: o arquivo foi alterado por fora (outra janela do mtsh) depois de lido.
var ErrChanged = errors.New("a configuração foi alterada em outra janela do mtsh")

func modTime(path string) time.Time {
	st, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

// Style devolve o ícone e a cor da pasta p.
func (f *File) Style(p string) FolderStyle { return f.FolderStyles[p] }

// SetStyle define o ícone e a cor da pasta p (vazio remove).
func (f *File) SetStyle(p string, st FolderStyle) {
	if st == (FolderStyle{}) {
		delete(f.FolderStyles, p)
		return
	}
	if f.FolderStyles == nil {
		f.FolderStyles = map[string]FolderStyle{}
	}
	f.FolderStyles[p] = st
}

// under diz se x é a pasta p ou está dentro dela.
func under(x, p string) bool { return x == p || strings.HasPrefix(x, p+"/") }

// moved troca o prefixo old por new em x (x precisa estar em old).
func moved(x, old, new string) string { return new + strings.TrimPrefix(x, old) }

// RenameFolder muda o caminho de uma pasta de servidores (renomear ou
// mover), levando junto subpastas, servidores e estilos.
func (f *File) RenameFolder(old, new string) { f.RenameFolderIn(SecSSH, old, new) }

// DeleteFolder apaga a pasta de servidores p e as subpastas (não mexe nos servidores).
func (f *File) DeleteFolder(p string) { f.DeleteFolderIn(SecSSH, p) }

// ---- seções do menu ----

// Cada seção do menu tem as suas pastas. Os estilos e as pastas fechadas das
// seções novas ficam nos mesmos mapas das de servidores, com a seção na
// frente da chave ("db:Produção"), pra config antiga continuar igual.
const (
	SecSSH  = ""     // servidores: Folders, Host.Folder
	SecDB   = "db"   // bancos: DBFolders, Database.Folder
	SecKube = "kube" // clusters: KubeFolders, KubeFolderOf
)

// FolderKey é a chave da pasta p da seção sec nos mapas de estilo e de pastas fechadas.
func FolderKey(sec, p string) string {
	if sec == SecSSH {
		return p
	}
	return sec + ":" + p
}

// FoldersOf devolve as pastas da seção.
func (f *File) FoldersOf(sec string) []string {
	switch sec {
	case SecDB:
		return f.DBFolders
	case SecKube:
		return f.KubeFolders
	}
	return f.Folders
}

func (f *File) setFolders(sec string, l []string) {
	switch sec {
	case SecDB:
		f.DBFolders = l
	case SecKube:
		f.KubeFolders = l
	default:
		f.Folders = l
	}
}

// AddFolder cria a pasta p na seção.
func (f *File) AddFolder(sec, p string) { f.setFolders(sec, append(f.FoldersOf(sec), p)) }

// ChildrenOf devolve as subpastas diretas de p na seção.
func (f *File) ChildrenOf(sec, p string) []string {
	var out []string
	for _, x := range f.FoldersOf(sec) {
		if Parent(x) == p {
			out = append(out, x)
		}
	}
	return out
}

// StyleOf e SetStyleOf: ícone e cor de uma pasta da seção.
func (f *File) StyleOf(sec, p string) FolderStyle { return f.FolderStyles[FolderKey(sec, p)] }

func (f *File) SetStyleOf(sec, p string, st FolderStyle) { f.SetStyle(FolderKey(sec, p), st) }

// KubeFolder é a pasta do cluster (contexto) no menu.
func (f *File) KubeFolder(ctx string) string { return f.KubeFolderOf[ctx] }

// SetKubeFolder põe o cluster numa pasta ("" = raiz).
func (f *File) SetKubeFolder(ctx, p string) {
	if p == "" {
		delete(f.KubeFolderOf, ctx)
		return
	}
	if f.KubeFolderOf == nil {
		f.KubeFolderOf = map[string]string{}
	}
	f.KubeFolderOf[ctx] = p
}

// RenameFolderIn muda o caminho de uma pasta da seção, levando junto
// subpastas, o que está dentro e os estilos.
func (f *File) RenameFolderIn(sec, old, new string) {
	l := f.FoldersOf(sec)
	for i, x := range l {
		if under(x, old) {
			l[i] = moved(x, old, new)
		}
	}
	switch sec {
	case SecDB:
		for i, d := range f.Databases {
			if d.Folder != "" && under(d.Folder, old) {
				f.Databases[i].Folder = moved(d.Folder, old, new)
			}
		}
	case SecKube:
		for c, p := range f.KubeFolderOf {
			if under(p, old) {
				f.KubeFolderOf[c] = moved(p, old, new)
			}
		}
	default:
		for i, h := range f.Hosts {
			if under(h.Folder, old) {
				f.Hosts[i].Folder = moved(h.Folder, old, new)
			}
		}
	}
	oldKey, newKey := FolderKey(sec, old), FolderKey(sec, new)
	styles := map[string]FolderStyle{}
	for k, v := range f.FolderStyles {
		if sectionOf(k) == sec && under(k, oldKey) {
			k = moved(k, oldKey, newKey)
		}
		styles[k] = v
	}
	f.FolderStyles = styles
	f.Normalize()
}

// DeleteFolderIn apaga a pasta p da seção e as subpastas. O que estava dentro
// (servidores, bancos, clusters) não é apagado; quem chama decide pra onde vai.
func (f *File) DeleteFolderIn(sec, p string) {
	var keep []string
	for _, x := range f.FoldersOf(sec) {
		if !under(x, p) {
			keep = append(keep, x)
		}
	}
	f.setFolders(sec, keep)
	key := FolderKey(sec, p)
	for k := range f.FolderStyles {
		if sectionOf(k) == sec && under(k, key) {
			delete(f.FolderStyles, k)
		}
	}
}

// sectionOf diz de qual seção é uma chave de estilo/pasta fechada.
func sectionOf(key string) string {
	for _, sec := range []string{SecDB, SecKube} {
		if strings.HasPrefix(key, sec+":") {
			return sec
		}
	}
	return SecSSH
}

// DefaultPath: $MTSH_CONFIG ou ~/.config/mtsh/hosts.yaml
func DefaultPath() string {
	if p := os.Getenv("MTSH_CONFIG"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "mtsh", "hosts.yaml")
}

func Load(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &File{}, nil
	}
	if err != nil {
		return nil, err
	}
	var f File
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	f.Normalize()
	f.seen = modTime(path)
	return &f, nil
}

// Save grava a config. Se o arquivo mudou desde que foi lido (outra janela do
// mtsh salvou), devolve ErrChanged sem gravar: regravar o que está na memória
// apagaria o que a outra janela fez.
// shortcut: duas janelas salvando no mesmo instante ainda podem passar pela
// conferência juntas; trocar por trava de arquivo se isso aparecer.
func (f *File) Save(path string) error {
	if !modTime(path).Equal(f.seen) {
		return ErrChanged
	}
	f.Normalize()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := yaml.Marshal(f)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	f.seen = modTime(path)
	return nil
}

// Normalize garante que toda pasta usada por um host (e seus pais) exista
// na lista de pastas, e ordena tudo.
func (f *File) Normalize() {
	sets := map[string]map[string]bool{SecSSH: {}, SecDB: {}, SecKube: {}}
	add := func(sec, p string) {
		p = strings.Trim(p, "/")
		for p != "" {
			sets[sec][p] = true
			p = Parent(p)
		}
	}
	for sec := range sets {
		for _, p := range f.FoldersOf(sec) {
			add(sec, p)
		}
	}
	for i := range f.Hosts {
		f.Hosts[i].Folder = strings.Trim(f.Hosts[i].Folder, "/")
		add(SecSSH, f.Hosts[i].Folder)
	}
	for i := range f.Databases {
		f.Databases[i].Folder = strings.Trim(f.Databases[i].Folder, "/")
		add(SecDB, f.Databases[i].Folder)
	}
	for c, p := range f.KubeFolderOf {
		if p = strings.Trim(p, "/"); p == "" {
			delete(f.KubeFolderOf, c)
			continue
		}
		f.KubeFolderOf[c] = p
		add(SecKube, p)
	}
	for sec, set := range sets {
		var l []string
		for p := range set {
			l = append(l, p)
		}
		sort.Strings(l)
		f.setFolders(sec, l)
	}
	for k := range f.FolderStyles {
		sec := sectionOf(k)
		name := k
		if sec != SecSSH {
			name = strings.TrimPrefix(k, sec+":")
		}
		if !sets[sec][name] {
			delete(f.FolderStyles, k) // estilo de pasta que não existe mais
		}
	}
	sort.SliceStable(f.Hosts, func(i, j int) bool {
		a, b := f.Hosts[i], f.Hosts[j]
		if a.Folder != b.Folder {
			return a.Folder < b.Folder
		}
		return a.Name < b.Name
	})
}

// Children devolve as subpastas diretas de p.
func (f *File) Children(p string) []string {
	var out []string
	for _, x := range f.Folders {
		if Parent(x) == p {
			out = append(out, x)
		}
	}
	return out
}

// HostsIn devolve os hosts que estão diretamente na pasta p.
func (f *File) HostsIn(p string) []Host {
	var out []Host
	for _, h := range f.Hosts {
		if h.Folder == p {
			out = append(out, h)
		}
	}
	return out
}

// Count devolve quantos hosts estão em p (incluindo subpastas).
func (f *File) Count(p string) int {
	n := 0
	for _, h := range f.Hosts {
		if h.InFolder(p) {
			n++
		}
	}
	return n
}

func Parent(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i]
	}
	return ""
}

func Base(p string) string {
	return p[strings.LastIndex(p, "/")+1:]
}

func ExpandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}
