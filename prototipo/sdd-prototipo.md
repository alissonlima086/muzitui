# SDD 001 — Protótipo de Cliente Subsonic TUI

**Status:** Proposto  
**Linguagem:** Go  
**Objetivo:** Validar a experiência de um cliente Subsonic interativo no terminal.

## 1. Objetivo

Desenvolver um protótipo funcional de um cliente Subsonic em Go, com interface TUI, navegação inspirada no Neovim e reprodução de áudio utilizando mpv.

O aplicativo deve iniciar diretamente pelo comando `music`, sem argumentos obrigatórios.

O protótipo prioriza a experiência de navegação e reprodução, não a implementação completa da API Subsonic.

## 2. Stack

| Componente | Tecnologia |
|---|---|
| Linguagem | Go |
| TUI | Bubble Tea v2 |
| Componentes | Bubbles v2 |
| Estilização | Lip Gloss v2 |
| HTTP | net/http |
| Player | mpv via JSON IPC |
| Persistência | SQLite |
| Configuração | TOML |
| API | Subsonic / OpenSubsonic |

Não utilizar Cobra nesta etapa.

## 3. Requisitos funcionais

### RF01 — Inicialização

- Executar diretamente com `music`.
- Abrir a interface em tela cheia.
- Adaptar o layout ao tamanho do terminal.
- Exibir mensagens amigáveis para erros de inicialização.

### RF02 — Navegação

Implementar os seguintes atalhos:

| Tecla | Ação |
|---|---|
| `j` / `k` | Mover seleção |
| `h` / `l` | Voltar / entrar |
| `gg` / `G` | Primeiro / último item |
| `Enter` | Abrir ou reproduzir |
| `Space` | Pausar / continuar |
| `/` | Pesquisar |
| `Tab` | Alternar painéis |
| `a` | Adicionar à fila |
| `?` | Exibir ajuda |
| `q` | Voltar ou sair |

Os atalhos devem respeitar o contexto, especialmente durante a digitação.

### RF03 — Interface

Criar três regiões principais:

1. **Navegação:** artistas, álbuns e biblioteca.
2. **Conteúdo:** músicas e resultados da seleção.
3. **Player:** música atual, artista, progresso e controles.

O layout deve responder ao redimensionamento do terminal.

### RF04 — Integração Subsonic

Implementar inicialmente:

- Configuração de URL, usuário e credencial.
- Teste de conexão com `ping`.
- Listagem de artistas e álbuns.
- Listagem das músicas de um álbum.
- Obtenção de URLs de streaming.
- Obtenção de capas por `getCoverArt`.

Utilizar respostas JSON quando suportadas pelo servidor.

### RF05 — Reprodução

Utilizar mpv como processo externo, controlado por JSON IPC.

Implementar:

- Play / pause.
- Próxima música.
- Música anterior.
- Volume.
- Posição e duração.
- Fila de reprodução em memória.

O player não deve bloquear a interface.

### RF06 — Capas

- Buscar capas utilizando a API Subsonic.
- Armazenar imagens em cache local.
- Renderizar imagens no terminal quando houver suporte.
- Oferecer fallback textual quando necessário.

Priorizar Kitty Graphics Protocol, sem exigir seu suporte para executar a aplicação.

### RF07 — Persistência

Utilizar SQLite para armazenar:

- Cache básico de artistas e álbuns.
- Metadados das músicas consultadas.
- Referências às capas armazenadas.

Utilizar TOML para configurações não sensíveis.

Não armazenar senhas em texto puro no banco ou arquivo de configuração.

## 4. Arquitetura

```text
cmd/music/
    main.go

internal/
    app/          # Inicialização e serviços
    tui/          # Interface Bubble Tea
    subsonic/     # Cliente HTTP
    player/       # Integração mpv
    storage/      # SQLite e cache
    config/       # Configuração TOML
```

### Regras arquiteturais

- A TUI não realiza requisições HTTP diretamente.
- O cliente Subsonic não conhece a interface.
- O player funciona independentemente da TUI.
- Operações de rede e I/O não bloqueiam o loop de eventos.
- Componentes devem ser reutilizáveis.
- Evitar abstrações e interfaces sem necessidade concreta.

## 5. Etapas de implementação

### Etapa 1 — Protótipo visual

- Inicializar projeto Go.
- Implementar Bubble Tea v2.
- Criar layout responsivo.
- Popular interface com dados fictícios.
- Implementar navegação estilo Vim.
- Criar componente visual do player.

**Critério:** navegar pela interface sem servidor configurado.

### Etapa 2 — Subsonic

- Implementar cliente HTTP.
- Configurar servidor.
- Testar autenticação.
- Listar biblioteca real.
- Buscar capas.

**Critério:** navegar por artistas, álbuns e músicas de um servidor real.

### Etapa 3 — Reprodução

- Inicializar mpv.
- Implementar comunicação JSON IPC.
- Reproduzir URLs de streaming autenticadas.
- Implementar fila e controles.
- Sincronizar progresso com a interface.

**Critério:** reproduzir músicas e controlar o player exclusivamente pelo teclado.

### Etapa 4 — Persistência e refinamento

- Adicionar SQLite.
- Implementar cache de metadados e capas.
- Tratar erros e estados de carregamento.
- Refinar redimensionamento e atalhos.

**Critério:** aplicação funcional, estável e utilizável em sessões normais.

## 6. Fora do escopo

Não implementar neste protótipo:

- Download e reprodução offline.
- Sincronização completa da biblioteca.
- Gerenciamento remoto de playlists.
- Scrobbling.
- MPRIS.
- Daemon de reprodução persistente.
- Múltiplos servidores simultâneos.
- Waveform e espectro em tempo real.
- Sistema avançado de temas.

Esses recursos serão considerados após a validação do protótipo.

## 7. Critérios de aceitação

O protótipo estará concluído quando:

- [ ] `music` iniciar diretamente a TUI.
- [ ] A navegação por teclado funcionar corretamente.
- [ ] A interface adaptar-se ao tamanho do terminal.
- [ ] O cliente conectar-se a um servidor Subsonic.
- [ ] Artistas, álbuns e músicas aparecerem na interface.
- [ ] As capas forem exibidas quando suportadas pelo terminal.
- [ ] O mpv reproduzir músicas do servidor.
- [ ] Play, pause, fila e volume funcionarem.
- [ ] A interface permanecer responsiva durante operações de rede.
- [ ] Configurações e cache persistirem entre execuções.

## 8. Resultado esperado

Um executável Go que funcione como cliente Subsonic TUI, com navegação inspirada no Neovim, reprodução via mpv e suporte inicial a capas de álbuns.

O protótipo deverá estabelecer uma base arquitetural simples e extensível para o desenvolvimento posterior de um music player completo.
