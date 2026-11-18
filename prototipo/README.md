# Protótipo de Cliente Subsonic TUI (`music`)

Protótipo interativo no terminal para servidores compatíveis com a API Subsonic / OpenSubsonic (Navidrome, Gonic, Airsonic, LMS, etc.), desenvolvido em Go com **Bubble Tea v2**, **Lip Gloss v2** e reprodução de áudio via **mpv (JSON IPC)**.

## Características

- **Execução direta**: Inicie com `./music` ou `go run ./cmd/music`.
- **Navegação Vim**: Navegue fluidamente com `h`, `j`, `k`, `l`, `gg`, `G`.
- **Painéis responsivos**:
  - **Navegação**: Artistas e álbuns.
  - **Conteúdo**: Faixas do álbum e metadados.
  - **Player**: Música atual, artista, barra de progresso suave, volume e fila.
- **Reprodução via mpv**: Controle via JSON IPC sem travar a interface gráfica.
- **Cache Local & Persistência**: SQLite para metadados e armazenamento em disco de capas.
- **Modo Offline / Demonstração**: Funciona imediatamente mesmo sem servidor configurado, populando a biblioteca com dados demonstrativos para validação rápida.
- **Suporte a capas de álbuns**: Detecção do protocolo Kitty Graphics com fallback textual elegante.

## Requisitos do Sistema

- Go 1.22+
- `mpv` instalado no sistema (opcional em modo demo)
- Opcional: Nix Flakes (`nix develop`)

## Como Executar

### 1. Usando Go diretamente

```bash
cd prototipo
go build -o music ./cmd/music
./music
```

### 2. Usando o ambiente Nix

Na raiz do repositório:

```bash
nix develop
cd prototipo
go run ./cmd/music
```

## Configuração

Copie o arquivo `config.example.toml` para `~/.config/music/config.toml` ou crie `config.toml` no diretório de execução:

```toml
[server]
url = "http://localhost:4533"
username = "seu_usuario"
password = "sua_senha"

[player]
mpv_socket = "/tmp/music-mpv.sock"
volume = 80

[storage]
db_path = "~/.local/share/music/music.db"
cover_cache_dir = "~/.cache/music/covers"
```

## Atalhos de Teclado

| Tecla | Ação |
|---|---|
| `j` / `↓` | Mover seleção para baixo |
| `k` / `↑` | Mover seleção para cima |
| `h` / `←` | Voltar (retornar para lista de artistas ou painel de navegação) |
| `l` / `→` | Entrar (abrir álbuns do artista ou focar no conteúdo) |
| `gg` / `G` | Ir para o primeiro / último item da lista |
| `Enter` | Reproduzir música selecionada ou abrir álbum/artista |
| `Space` | Pausar / continuar reprodução |
| `Tab` | Alternar foco entre painel de Navegação e Conteúdo |
| `a` | Adicionar música selecionada (ou álbum inteiro) à fila |
| `n` | Próxima música da fila |
| `p` | Música anterior da fila |
| `+` / `=` | Aumentar volume (+5%) |
| `-` | Diminuir volume (-5%) |
| `→` / `←` | Avançar / retroceder 5 segundos na música |
| `/` | Pesquisa / filtro em tempo real |
| `?` | Abrir / fechar janela de ajuda com todos os atalhos |
| `q` | Voltar nível ou sair da aplicação |
