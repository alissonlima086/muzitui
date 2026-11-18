# Music — Reprodutor de Música Local TUI em Go

Reprodutor de áudio local no terminal com interface TUI (Bubble Tea v2), navegação inspirada no Neovim, reprodução de alta fidelidade via mpv (JSON IPC), biblioteca indexada em SQLite local e scrobbling para ListenBrainz.

Não depende de conexão com a internet ou servidor externo para tocar sua música local.

## 🚀 Início Rápido

### Requisitos

- **Go 1.22+**
- **mpv** instalado no sistema
- (Opcional) **Nix** com suporte a Flakes

### Configuração

Copie o arquivo de exemplo para `.env`:

```bash
cp .env.example .env
```

Edite o `.env` conforme necessário:

```dotenv
MUSIC_DIRS=/mnt/hd/Music/
SCAN_ON_STARTUP=true
DATABASE_PATH=./data/music.db
MPV_PATH=mpv
DEFAULT_VOLUME=80
LISTENBRAINZ_ENABLED=false
LISTENBRAINZ_TOKEN=
```

### Compilar e Executar

Direto com Go:

```bash
go build -o music ./cmd/music
./music
```

Ou usando o ambiente Nix:

```bash
nix develop
go run ./cmd/music
```

## ⌨️ Navegação e Atalhos

### Navegação (Estilo Vim)

| Tecla | Ação |
|---|---|
| `j` / `↓` | Mover cursor para baixo |
| `k` / `↑` | Mover cursor para cima |
| `h` / `←` | Voltar nível / focar sidebar lateral |
| `l` / `→` | Entrar no item selecionado / focar conteúdo |
| `gg` / `G` | Ir para o primeiro / último item da lista |
| `Tab` | Alternar foco entre Sidebar e Conteúdo |
| `Ctrl+B` | Ocultar ou exibir Sidebar lateral |

### Reprodução & Player

| Tecla | Ação |
|---|---|
| `Enter` | Tocar faixa / abrir álbum selecionado |
| `Space` | Pausar / retomar reprodução |
| `a` | Adicionar faixa selecionada (ou álbum) à fila |
| `f` | Favoritar / desfavoritar faixa selecionada |
| `n` / `p` | Próxima / anterior faixa da fila |
| `→` / `←` | Avançar / retroceder 5 segundos |
| `+` / `=` | Aumentar volume (+5%) |
| `-` | Diminuir volume (-5%) |

### Modos & Comandos

| Tecla | Ação |
|---|---|
| `/` | **Busca global** em tempo real por artistas, álbuns, faixas e playlists |
| `:` | **Modo de comandos** (`:rescan`, `:queue`, `:help`, `:quit`, `:listenbrainz status`, `:listenbrainz sync`) |
| `?` | Exibir / fechar janela modal de ajuda |
| `q` | Voltar nível ou sair do aplicativo |

## 📁 Estrutura do Projeto

```text
├── flake.nix               # Ambiente de desenvolvimento Nix
├── flake.lock
├── go.mod                  # Módulo oficial da raiz
├── go.sum
├── .env.example            # Modelo de configuração
├── .gitignore
├── README.md               # Documentação oficial
├── docs/                   # Especificações e SDD
│   └── SDD-001-music-player-local.md
├── cmd/
│   └── music/              # Ponto de entrada do executável 'music'
│       └── main.go
├── internal/
│   ├── app/                # Coordenação de serviços e ciclo de vida
│   ├── config/             # Leitura do .env e variáveis de ambiente
│   ├── library/            # Scanner local, extração de tags e capas
│   ├── storage/            # SQLite, migrações versionadas e busca FTS
│   ├── player/             # Controlador mpv via JSON IPC e fila
│   ├── listenbrainz/       # Cliente HTTP ListenBrainz e fila de scrobble
│   └── tui/                # Interface Bubble Tea v2, Lip Gloss v2, Kitty
└── prototipo/              # Protótipo Subsonic inicial preservado
```

## 🧪 Testes

Para executar toda a suíte de testes do projeto oficial:

```bash
go test -v ./...
```
