# mtsh

Gerenciador de conexões SSH no terminal, com cara de aplicativo.

![mtsh: pastas, cards com o logo da distro, sessão em aba, cadastro e busca](docs/preview.gif)

Seus servidores ficam organizados em pastas, aparecem como cards com o logo da distro, e cada conexão abre numa aba dentro do próprio mtsh. Tudo no terminal, com teclado ou mouse.

> A interface do mtsh é em português.

## Comandos rápidos

```sh
# instalar
curl -fsSL https://raw.githubusercontent.com/missa-thecreator/mtsh/main/install.sh | sh

# abrir
mtsh

# atualizar
mtsh --atualizar

# instalar os ícones das distros (se pulou na instalação)
mtsh --instalar-icones

# ver a versão
mtsh --version
```

Pra desinstalar, veja [Desinstalar](#desinstalar).

## Recursos

- **Menu por seção:** SSH, Bancos e Clusters, cada uma com as suas **pastas** (ícone e cor, aninhadas como você quiser).
- **Cards** com o logo da distro de cada servidor (Ubuntu, Debian, Mint, Red Hat, Rocky, Fedora, Arch, Alpine e outras). O mtsh detecta a distro na primeira conexão.
- **Abas de sessão:** cada conexão abre numa aba, e dá pra ter várias ao mesmo tempo. `vim`, `htop` e companhia funcionam dentro delas.
- **Cadastro simples:** senha, chave colada na hora, ou automático (ssh-agent e `~/.ssh/config`).
- **Busca** por nome, IP, pasta ou tag.
- **Usa o `ssh` do sistema:** suas configurações, chaves e `known_hosts` continuam valendo.
- **SFTP** na mesma aba da sessão (`alt+s`), sem logar de novo.
- **Bancos de dados** (MySQL, MariaDB, PostgreSQL): editor SQL, resultado em grade e export pra CSV. Chega no banco direto, por um túnel SSH num servidor cadastrado ou por port-forward num cluster Kubernetes.
- **Kubernetes:** os clusters do seu kubeconfig viram cards. Cada um abre num terminal com o `kubectl` já apontando pra ele, e o `alt+v` mostra pods, deployments, services, ingress, eventos, config, storage, nós e RBAC.

## Instalar

```sh
curl -fsSL https://raw.githubusercontent.com/missa-thecreator/mtsh/main/install.sh | sh
```

O instalador:
- detecta o sistema e baixa a versão mais recente;
- confere o checksum;
- instala em `~/.local/bin`;
- pergunta se você quer instalar os ícones das distros.

Feito pra **Linux** (x86_64 e ARM). Também roda no **WSL**, no Windows. Os pacotes pra macOS existem, mas ainda não foram testados.

Prefere instalar na mão? Baixe o pacote do seu sistema em [Releases](https://github.com/missa-thecreator/mtsh/releases) e rode:

```sh
./install.sh --from mtsh_<versão>_linux_amd64.tar.gz
```

### Ícones das distros

Quem desenha os logos é a fonte do terminal, e o mtsh já traz a fonte necessária dentro dele. Pra instalar, abra os **Ajustes** (tecla `,`) ou rode `mtsh --instalar-icones`.

- **Linux:** se você já usa uma Nerd Font, o mtsh percebe e não instala nada. Senão, ele instala a `Symbols Nerd Font Mono` no seu usuário e cria uma regra no fontconfig pra ela servir de reserva. Assim os logos aparecem no GNOME Terminal, Konsole, Alacritty, kitty, foot e outros, sem configurar nada no terminal. O WezTerm já vem com os ícones.
- **Num servidor via SSH:** quem desenha os logos é o terminal do **seu computador**, então a fonte precisa estar nele. Rode `mtsh --instalar-icones` na sua máquina.
- **WSL:** instala as fontes no Windows e configura o Windows Terminal e o terminal do VS Code. Antes de editar cada configuração, guarda uma cópia como `settings.json.bak-mtsh`.

Se preferir não instalar fonte, escolha **Bolinha na cor da distro** nos Ajustes.

## Atualizar

O mtsh avisa no rodapé quando sai uma versão nova. Ele consulta o GitHub em segundo plano, no máximo uma vez por dia. Pra atualizar:

```sh
mtsh --atualizar
```

Ou pelos **Ajustes** (tecla `,`) → **Atualizar**. O mtsh baixa o pacote do seu sistema, confere o checksum e troca o binário. Servidores, pastas, chaves e senhas não são tocados. Depois é só fechar e abrir o mtsh.

Pra desligar o aviso: `export MTSH_NO_UPDATE_CHECK=1`.

## Usar

```sh
mtsh
```

| Tecla | O que faz |
|---|---|
| `enter` | conectar (abre numa aba) |
| `t` | conectar em tela cheia |
| `a` / `e` / `d` | novo, editar, apagar servidor |
| `n` | nova pasta (`e` numa pasta edita nome, ícone e cor) |
| `/` | buscar |
| `ctrl+b` | numa aba de sessão, volta pro Início |
| rodinha, `shift+↑↓`, `shift+PgUp/PgDn` | numa aba de sessão, rola o histórico (digitar volta pro fim) |
| arrastar com o mouse | numa aba de sessão, seleciona o texto |
| botão direito (ou do meio) | numa aba de sessão, copia o texto selecionado; sem seleção, cola |
| `ctrl+v` | numa aba de sessão, cola |
| `alt+s` ou clicar em **Sftp** na barra da aba | numa aba de sessão, troca o terminal pelo gerenciador de arquivos (local à esquerda, servidor à direita; usa a mesma conexão, sem logar de novo) |
| `←` `→` no menu | fecha e abre a seção ou pasta (`←` num item sobe pra pasta dele) |
| `n` | nova pasta na seção em que você está (SSH, Bancos ou Clusters) |
| seção **Bancos** no menu | bancos de dados (veja [Bancos de dados](#bancos-de-dados)) |
| seção **Clusters** no menu | clusters Kubernetes (veja [Kubernetes](#kubernetes)) |
| `w`, `o` | no SFTP (no WSL): leva o painel Local pra sua pasta do Windows (`/mnt/c/Users/…`); abre a pasta do painel Local no Explorador de Arquivos; arrastar arquivos do Explorer pra janela (ou colar o caminho) envia pro painel Remoto |
| `enter`/`F5`, `F2`, `F7`, `F8` | no SFTP: entra na pasta ou copia pro outro lado, renomeia, nova pasta, apaga (`tab` troca de painel e passa pela lista de transferências, onde `p` pausa ou continua e `x` cancela a destacada; o ‖/▸ e o × de cada linha fazem o mesmo com o mouse; cancelada ou interrompida, a transferência fica na lista com ↻ (ou `r`) pra retomar de onde parou, inclusive depois de reconectar a aba, `ctrl+c` cancela todas, `esc` volta pra pasta anterior e, na primeira, pro terminal) |
| `1`–`9` | no Início, vai pra aba |
| `,` | ajustes |
| `q` | sair |

### Bancos de dados

Na seção **Bancos** do menu, os bancos aparecem como cards: `a` cadastra, `e` edita, `d` apaga e `enter` abre numa aba. MySQL, MariaDB e PostgreSQL. A seção tem as suas próprias pastas (`n` cria; no cadastro do banco, **Pasta** escolhe onde ele fica).

No cadastro, **Acesso** escolhe por onde o mtsh chega no banco:

- **Direto:** do seu computador, como `mysql -h ip -u usuario -p`.
- **Via um servidor cadastrado:** túnel SSH por ele, sem abrir porta no banco. Reaproveita a aba do servidor, se estiver aberta; senão entra em segundo plano com a chave ou a senha salva.
- **Via um cluster:** `kubectl port-forward` até o service do banco. O **Host** é `namespace/service` (ex: `banco/postgres`).

Sem senha salva, o mtsh pergunta ao conectar e oferece lembrar. Só grava se a senha funcionar. Sem base no cadastro, a aba mostra as bases pra escolher.

| Tecla | Na aba do banco |
|---|---|
| `F5` (ou `ctrl+e`) | roda o comando onde está o cursor; com um trecho selecionado, roda todos os comandos dele, em ordem |
| `shift+setas`, `ctrl+a`, arrastar | seleciona texto no editor (`ctrl+c` copia, `esc` desfaz) |
| `tab` | troca entre a lista de tabelas, o editor e o resultado |
| `enter` (ou 2 cliques) | na lista, abre a tabela; no resultado, mostra o valor inteiro da célula |
| `y` | copia a célula |
| `e` | exporta o resultado pra CSV (roda a consulta de novo, sem o limite de 1000 linhas da tela) |
| `ctrl+c` | cancela o comando em andamento |
| `esc` | volta pra lista; na lista, fecha a aba |

A borda entre a lista e o editor dá pra arrastar com o mouse.

### Kubernetes

Na seção **Clusters** do menu, cada contexto do seu kubeconfig (`~/.kube/config` ou `$KUBECONFIG`) vira um card. A seção tem as suas pastas: `n` cria e `e` no cluster escolhe a pasta dele (fica na config do mtsh; o kubeconfig não muda). Precisa do `kubectl` instalado: o mtsh usa ele, como usa o `ssh`, então qualquer login que o kubectl aceita (certificado, token, plugins de nuvem) funciona.

`enter` no card abre um **terminal** com o `kubectl` já apontando pro cluster. Pra isso o mtsh põe um kubeconfig provisório (só com o contexto) na frente do seu: o seu arquivo não muda, e trocar de contexto ali não afeta os outros terminais.

`alt+v` troca o terminal pela **visualização**: namespaces à esquerda e as listas à direita.

| Tecla | Na visualização |
|---|---|
| `←` `→` (ou `1`–`9`) | troca de lista: Pods, Deployments, Services, Ingress, Events, Config, Storage, Nodes, RBAC |
| `tab` | vai e volta da lista de namespaces |
| `/` | busca na lista (continua valendo ao trocar de lista); `esc` limpa |
| `d` / `v` | describe / YAML do item (no YAML dos Secrets os valores ficam escondidos) |
| `e` | edita o item com `kubectl edit`, depois de confirmar (só aplica ao salvar e fechar o editor) |
| `y` | copia o nome |
| `r` | atualiza (a lista também se atualiza sozinha) |
| `alt+v` | volta pro terminal |

Nas listas:

- **Pods:** `enter` abre as ações; `s` shell no container; `L` logs ao vivo; `p` logs do container anterior (o que caiu); `f` port-forward; `x` apaga o pod (com dono, sobe outro no lugar).
- **Deployments:** `enter` mostra os pods; `L` logs de todos os pods; `R` reinicia (rollout restart); `S` escala.
- **Services:** `enter` mostra os pods; `f` port-forward.
- **Ingress:** Ingress e IngressRoute do Traefik; marca em vermelho a rota que aponta pra um service ou porta que não existe.
- **RBAC:** `enter` mostra o que a conta pode fazer; `a` mostra também os bindings do sistema.

Linha vermelha ou âmbar: o rodapé diz o motivo.

Shell, logs, edição e port-forward abrem em abas de terminal. Nos logs, `/` busca e `n`/`N` andam entre as ocorrências; se a conexão cair, o mtsh reconecta sozinho na mesma aba. Fechar a aba de port-forward fecha o túnel.

Ações que mudam o cluster (editar, reiniciar, escalar, apagar pod) sempre pedem confirmação.

### Onde ficam os dados

Tudo fica em `~/.config/mtsh/`:

- `hosts.yaml`: servidores, bancos, pastas das seções e o que está aberto ou fechado no menu.
- `keys/`: chaves coladas no mtsh (permissão 600).
- `passwords.json`: senhas salvas, dos servidores e dos bancos (permissão 600, legível só pelo seu usuário, como as chaves em `~/.ssh`).

Não coloque `keys/` nem `passwords.json` em backup público ou em repositório de dotfiles.

## Desinstalar

Remova o programa e o cache:

```sh
rm ~/.local/bin/mtsh
rm -rf ~/.cache/mtsh
```

Se quiser apagar também os seus servidores, as chaves coladas e as senhas salvas:

```sh
rm -rf ~/.config/mtsh
```

### Desfazer os ícones das distros (Linux)

```sh
rm ~/.local/share/fonts/SymbolsNerdFontMono-Regular.ttf
rm ~/.config/fontconfig/conf.d/99-mtsh-symbols.conf
fc-cache -f
```

### Desfazer os ícones das distros (WSL)

Se você instalou os ícones no WSL, o mtsh mexeu em três lugares do Windows. Antes de editar cada configuração, ele guardou uma cópia ao lado do original:

1. **Windows Terminal:** volte a fonte pra Cascadia Mono em Configurações → seu perfil → Aparência → Tipo de fonte. Ou restaure a cópia `settings.json.bak-mtsh`, que fica na mesma pasta do `settings.json` do Windows Terminal.
2. **VS Code:** apague a linha `terminal.integrated.fontFamily` do seu `settings.json`, ou restaure o `settings.json.bak-mtsh` da mesma pasta.
3. **Fontes:** em Configurações do Windows → Personalização → Fontes, procure **Cascadia Mono NF** e **Symbols Nerd Font Mono** e clique em Desinstalar.

## Compilar do código

Precisa de Go 1.23.

```sh
git clone https://github.com/missa-thecreator/mtsh.git
cd mtsh
go run .                                  # rodar
go run . --config ./hosts.example.yaml    # com servidores de exemplo
go test ./...                             # testes
./scripts/build.sh v0.2.0                 # pacotes em dist/
```

## Contribuir

Issues e pull requests são bem-vindos.

- O desenvolvimento acontece na branch **`dev`**: abra o pull request pra ela.
- Antes de abrir o PR, rode `go vet ./...` e `go test ./...`.
- Use mensagens de commit no padrão [Conventional Commits](https://www.conventionalcommits.org/pt-br/): `feat: ...` pra recurso novo, `fix: ...` pra correção, `docs: ...`, `chore: ...` etc.

### Como sai uma versão

Quando a `dev` vai pra **`main`**, o GitHub Actions roda os testes, calcula a próxima versão pelos commits e publica a release sozinho:

| Commits desde a última versão | Exemplo |
|---|---|
| algum `feat:` | v0.2.4 → **v0.3.0** |
| só `fix:`, `chore:` e outros | v0.2.4 → **v0.2.5** |
| `feat!:` ou `BREAKING CHANGE` | v1.2.3 → **v2.0.0** (antes da 1.0, sobe o número do meio) |
| só documentação (`*.md`, `docs/`) | não lança versão |

Quem usa o mtsh recebe o aviso de versão nova e atualiza com `mtsh --atualizar`.

## Licença

[MIT](LICENSE). Pode usar, modificar e distribuir à vontade, mantendo o aviso de copyright.

As fontes embutidas mantêm as licenças originais, que vão em cada pacote: Cascadia Mono NF (SIL Open Font License, Microsoft) e Symbols Nerd Font (MIT).

O emulador de terminal das abas é uma cópia do [vt10x](https://github.com/hinshun/vt10x) (MIT, James Gray), em `internal/vt10x`, com o histórico de rolagem acrescentado pelo mtsh.
