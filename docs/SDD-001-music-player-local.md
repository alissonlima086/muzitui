# SDD 001 — Music Player Local TUI em Go

**Status:** Aprovado para início de implementação  
**Versão:** 1.0 — 18/11/2026  
**Escopo:** Primeira versão funcional (MVP)  
**Nome do executável provisório:** `music`  
**Repositório:** raiz atual de `cli-subsonic/` (nome provisório)

## 1. Visão geral

Construir um reprodutor de música **local**, terminal-first, em Go, com TUI interativa inspirada na navegação do Neovim, reprodução por mpv, biblioteca indexada em SQLite, capas de álbuns/faixas e scrobbling direto para ListenBrainz. A aplicação **não depende de Subsonic, servidor de mídia nem conexão à internet para tocar música**. A rede é usada apenas para funcionalidades externas como ListenBrainz.

O comando `music` inicia imediatamente a TUI. A pasta `prototipo/` permanece como referência e fonte de componentes reaproveitáveis; a implementação oficial será criada **na raiz do repositório**, sem alterar o protótipo até a migração ser validada.

## 2. Decisões tecnológicas

| Área | Decisão |
|---|---|
| Linguagem | Go |
| Interface | Bubble Tea v2, Bubbles v2, Lip Gloss v2 |
| Reprodução | mpv, processo externo controlado via JSON IPC |
| Persistência | SQLite, migrações versionadas, foreign keys habilitadas |
| Busca | SQLite FTS5, com fallback caso indisponível |
| Configuração | `.env` local, carregado na inicialização; `.env.example` versionado |
| Metadados | Leitura de tags de áudio, com fallback para nome de arquivo |
| Capas | Imagem embutida no arquivo; depois imagem externa da pasta; fallback visual |
| Integração externa | ListenBrainz via `net/http` |
| CLI | Entrada direta `music`; sem Cobra no MVP |
| Ambiente de desenvolvimento | Preservar `flake.nix` e `flake.lock` existentes |

Bibliotecas de leitura de tags, SQLite e imagens serão selecionadas durante a implementação, com justificativa e testes; evitar dependências que exijam serviços externos.

## 3. Configuração e diretório inicial

O arquivo `.env` será lido a partir do diretório de execução/projeto no desenvolvimento; a localização para instalação distribuída deverá ser definida antes do empacotamento. Não depender permanentemente do *current working directory* para localizar configuração ou banco.

Exemplo de `.env.example`:

```dotenv
MUSIC_DIRS=/mnt/hd/Music/
SCAN_ON_STARTUP=true
DATABASE_PATH=./data/music.db
MPV_PATH=mpv
DEFAULT_VOLUME=80
LISTENBRAINZ_ENABLED=false
LISTENBRAINZ_API_URL=https://api.listenbrainz.org
LISTENBRAINZ_TOKEN=
```

- O `.env` real e `data/` devem estar no `.gitignore`; nunca registrar token em log, screenshot, mensagem de erro ou arquivo de exemplo.
- **Nesta versão, não usar Secret Service.** O token poderá ficar no `.env` local, com permissão `0600`, em máquina de uso pessoal. Isso reduz exposição acidental, **mas não criptografa** o segredo nem protege contra processos do mesmo usuário ou comprometimento da conta.
- Se `LISTENBRAINZ_ENABLED=true` e não houver token, o player continua operando; a TUI informa que o scrobbling está desativado/pendente de configuração.
- Caminhos devem ser validados e tratados com espaços, Unicode e permissões de acesso. Futuramente admitir múltiplas pastas, sem impor separação ambígua por vírgulas em caminhos.

### Conjunto de teste inicial

Raiz: `/mnt/hd/Music/`.

No momento, há a pasta `Xandria/` com subpastas:

```text
Xandria/
├── 2003 - Kill the sun/
├── 2004 - Ravenheart/
├── 2005 - India/
├── 2007 - Salome - The seventh veil/
├── 2012 - Neverworld's end/
├── 2014 - Sacrificium/
├── 2015 - Fire & Ashes/
├── 2017 - Theater Of Dimensions/
├── 2023 - The Wonders Still Awaiting/
├── 2024 - Universal Tales/
└── 2026 - Eclipse/
```

Esses nomes servem como **fixtures reais de diretório**, não como garantia de conteúdo ou tags. O scanner deve funcionar também com músicas avulsas, arquivos sem tags, compilações e estruturas arbitrárias.

## 4. Requisitos funcionais

### RF-01 — Inicialização
- Executar `music` abre a TUI diretamente, sem subcomando obrigatório.
- Exibir biblioteca previamente indexada imediatamente; não bloquear a interface durante o scan.
- Exibir estado de varredura, erros de diretório e ausência de músicas sem encerrar inesperadamente.

### RF-02 — Scanner local
- Percorrer recursivamente as pastas configuradas e identificar formatos suportados conforme capacidade real de leitura/reprodução.
- Extrair título, artistas, artista do álbum, álbum, número de faixa/disco, duração, identificadores MusicBrainz quando presentes, e referência de capa.
- Usar metadados embutidos como prioridade; usar nome do arquivo/pasta apenas como fallback.
- Registrar caminho, tamanho e tempo de modificação para detectar mudanças; executar atualização incremental e comando de rescan manual.
- Tratar arquivos inacessíveis/corrompidos sem abortar a varredura completa.
- Arquivos ausentes devem ser sinalizados ou removidos do índice com política segura, sem apagar playlists/histórico indevidamente.

### RF-03 — Biblioteca e organização
- Visualizações independentes para **Artists, Albums, Tracks, Singles, Playlists, Favorites e Queue**.
- Distinguir música avulsa de lançamento do tipo single; **não inferir single apenas porque não há álbum**. Se o tipo não puder ser identificado, usar categoria apropriada/sem classificação.
- Artistas, álbuns e músicas devem ser entidades relacionadas; preservar artistas de faixa e de álbum, inclusive compilações.
- Playlists locais com ordem estável e inclusão/remoção de faixas. Favoritos locais.
- Fila de reprodução separada de playlists permanentes.

### RF-04 — Busca global
- `/` abre a busca, **como já acontece no protótipo**; `Enter` confirma e `Esc` cancela/sai do modo de edição.
- Pesquisar artistas, álbuns, faixas e playlists, com resultados agrupados/identificados pelo tipo.
- Busca não depende da seção atualmente aberta. Resultados devem permitir abrir, tocar ou adicionar à fila.
- Implementar com SQLite FTS5 quando disponível; manter consultas parametrizadas.

### RF-05 — Navegação e comandos
- `j/k`: mover seleção; `h/l`: voltar/entrar; `gg/G`: início/fim; `Tab`: alternar foco; `Enter`: abrir/tocar; `Space`: play/pause; `a`: adicionar à fila; `?`: ajuda; `Ctrl+B`: recolher/mostrar sidebar; `q`: voltar/sair conforme contexto.
- `:` abre **modo de comandos**, separado da busca `/`, com parsing e mensagens de erro claras.
- Comandos iniciais: `:rescan`, `:queue`, `:help`, `:quit`, `:listenbrainz status`, `:listenbrainz sync`. Comandos de configuração podem vir em etapa posterior.
- Em campos de texto, atalhos de navegação não devem interceptar a digitação.
- Não exibir texto promocional como “Navegação Vim” no cabeçalho; mostrar atalhos sob demanda em `?`.

### RF-06 — Player mpv
- Iniciar mpv como processo filho com IPC local; tocar caminhos de arquivos com tratamento correto de espaços e caracteres especiais.
- Implementar play/pause, próximo/anterior, seek, volume, shuffle/repeat básicos e fila.
- Sincronizar estado real do mpv (posição, duração, pausa, fim, erro) com a TUI, sem bloquear a renderização.
- Encerrar/limpar processos e sockets corretamente. No MVP, sair da aplicação pode encerrar a reprodução; daemon persistente fica fora do escopo.

### RF-07 — Capas
- Priorizar imagem embutida da faixa; fallback para imagem do álbum/pasta (`cover`, `folder`, `front`, extensões comuns); por último placeholder.
- Evitar escolher imagem de pasta não relacionada arbitrariamente.
- Fazer cache de miniaturas com invalidação por alteração do arquivo/origem.
- Suportar imagem real no terminal compatível (preferencialmente Kitty Graphics), com fallback para terminais sem suporte; não exigir protocolo gráfico para iniciar.
- Evitar cintilação e resíduos de imagens quando painel, seleção ou terminal forem redimensionados.

### RF-08 — SQLite
- Banco local persistente com migrações versionadas e transações nas operações de indexação.
- Entidades mínimas: `artists`, `albums`, `tracks`, relações artista-faixa/álbum quando necessárias, `playlists`, `playlist_tracks`, `favorites`, `playback_history`, `scrobble_queue` e índice de busca.
- Preservar IDs estáveis sempre que possível durante rescans; usar caminhos como localização, não como única identidade conceitual da gravação.
- Histórico e scrobbling são independentes: ouvir música não exige integração externa habilitada.

### RF-09 — ListenBrainz
- Ler token de `LISTENBRAINZ_TOKEN` no `.env`, sem Secret Service nesta versão.
- Validar credencial com endpoint apropriado e apresentar estado da integração sem expor o token.
- Enviar `playing_now` ao iniciar faixa, quando habilitado e conectado.
- Registrar listen elegível uma única vez por reprodução conforme política explícita e testável (inicialmente, faixa com duração suficiente e reprodução efetiva de pelo menos 50% ou 4 minutos, o que ocorrer primeiro; política revisável).
- Gravar primeiro evento elegível na `scrobble_queue` SQLite; tentar envio de forma assíncrona; repetir falhas transitórias com backoff, evitando envios duplicados locais.
- Manter timestamp e snapshot de metadados no evento para permitir envio após arquivo ser movido/removido.
- Não confundir `playing_now` com listen definitivo. Envio confirmado deve ser marcado no banco; timeout após envio pode ter resultado ambíguo e exige estratégia conservadora de retry.
- Falha de API, ausência de internet ou token inválido **nunca interrompem reprodução**.

## 5. Especificação da interface

### Layout
- **Sidebar compacta à esquerda**, inspirada na árvore de arquivos do Neovim, com largura inicial aproximada de 24 colunas e ajuste conforme tamanho do terminal.
- A sidebar mostra **categorias de biblioteca**, não uma lista gigante de artistas na raiz.
- **Painel principal** ocupa a maior parte da largura e apresenta lista, detalhes, capa e conteúdo conforme a seção.
- **Player inferior** persistente, com faixa atual, artista, progresso, duração, volume, fila e estado.
- Campo de busca e linha de comandos são **temporários**, acionados por `/` e `:`; não reservar uma barra vazia permanente.
- Diferenciar visualmente **seleção** e **música tocando**; a reprodução não deve mover automaticamente o cursor.
- Terminal estreito: sidebar recolhível, informações truncadas com segurança, sem overflow ou crashes.

### Telas mínimas
1. Biblioteca: artistas/álbuns/faixas.
2. Detalhe do álbum: capa, título, artista, ano e lista de faixas.
3. Busca global com identificação do tipo do resultado.
4. Playlists e fila.
5. Ajuda de atalhos e mensagens de estado.

### Futuro previsto, não obrigatório no MVP
- Waveform pré-calculada por arquivo e cacheada; visualizador FFT em tempo real; player expandido; temas; MPRIS; daemon; integração adicional.
- Reservar limites/componentes de interface para essas funções, **sem implementar abstrações vazias**.

## 6. Estrutura de diretórios proposta

```text
cli-subsonic/                  # nome provisório
├── flake.nix
├── flake.lock
├── go.mod
├── go.sum
├── .env.example
├── .gitignore
├── README.md
├── docs/
│   └── SDD-001.md
├── cmd/
│   └── music/
│       └── main.go
├── internal/
│   ├── app/
│   ├── config/
│   ├── library/             # scan e metadados
│   ├── storage/             # SQLite e migrações
│   ├── player/              # mpv e fila
│   ├── listenbrainz/        # cliente HTTP e scrobbling
│   └── tui/                 # views, componentes, estilos, teclas
└── prototipo/               # referência; não é o aplicativo oficial
```

A pasta `music` existente na raiz deve ser inspecionada antes de substituir/remover: pode ser um binário de build. **Não apagar arquivos automaticamente.** O caminho do banco de desenvolvimento é configurável; para instalação final, preferir diretórios XDG de dados/configuração.

## 7. Estratégia de reaproveitamento

- Inspecionar primeiro `prototipo/internal/tui/`, `player/`, `storage/`, `config/` e testes; migrar seletivamente o que é independente do Subsonic.
- Remover a dependência de `internal/subsonic` do novo aplicativo; não carregar modelos remotos para dentro do domínio local.
- Preservar comportamento já validado da busca `/`, navegação, estilos e integração mpv onde estiverem corretos.
- Não modificar nem excluir `prototipo/` até a aplicação raiz cumprir os critérios de aceitação.
- Atualizar o flake para desenvolver/executar o projeto da raiz, mantendo o ambiente Nix funcional.

## 8. Plano de implementação e entregas

### Fase 0 — Auditoria e bootstrap
- Ler estrutura/código do protótipo e dependências reais.
- Criar `go.mod` e entrypoint na raiz; configurar `.env.example`, `.gitignore`, diretórios e testes.
- Definir política de banco e migrações.
- **Aceite:** `go test ./...` e `go run ./cmd/music` funcionam na raiz; protótipo permanece intacto.

### Fase 1 — Scanner e biblioteca
- Indexar `/mnt/hd/Music/` em SQLite; extrair tags; exibir artistas/álbuns/faixas; rescan incremental.
- **Aceite:** álbuns da Xandria e suas faixas aparecem a partir dos arquivos reais; músicas sem tags não desaparecem; falha em um arquivo não interrompe scan.

### Fase 2 — TUI e navegação
- Migrar/refatorar componentes do protótipo; sidebar compacta, painéis responsivos, busca `/`, modo `:`, ajuda e listas independentes.
- **Aceite:** navegar inteiramente por teclado, buscar globalmente e redimensionar sem quebrar layout.

### Fase 3 — Reprodução e capas
- Integrar mpv com biblioteca local, fila e progresso; carregar capas com fallback.
- **Aceite:** tocar arquivos reais da biblioteca e visualizar capa em terminal compatível; ausência de capa não impede reprodução.

### Fase 4 — ListenBrainz
- Configurar token `.env`, validar autenticação, `playing_now`, política de listens, fila SQLite e retry.
- **Aceite:** um listen elegível gera um registro persistente e é enviado quando possível; sem rede a música segue tocando e o evento permanece pendente.

### Fase 5 — Estabilização
- Playlists, favoritos, histórico local, tratamento de erros, testes de integração e documentação de execução.
- **Aceite:** uso diário básico sem depender de servidor de mídia ou internet.

## 9. Requisitos não funcionais

- TUI responsiva durante scans, leitura de capas, I/O e requisições externas.
- Concorrência controlada e cancelamento de tarefas no encerramento.
- SQLite com operações transacionais e migrações reexecutáveis/seguras.
- Caminhos, nomes e tags Unicode; tratamento de arquivos grandes, vazios e corrompidos.
- Logs sem tokens nem conteúdo sensível; mensagens úteis de erro.
- Testes unitários para scanner, parser de metadados, comandos, fila, critério de scrobble e banco; mocks de mpv/HTTP em testes.
- Sem exigência de conexão externa para inicialização ou reprodução.

## 10. Fora do escopo do MVP

Subsonic/OpenSubsonic, streaming remoto, downloads, multiusuário, sincronização entre dispositivos, Secret Service, daemon persistente, MPRIS, waveform, espectro FFT e edição avançada de tags. Não adicionar essas funcionalidades incidentalmente durante as fases iniciais.

## 11. Critérios de aceitação globais

- [ ] `music` abre a TUI diretamente a partir da implementação na raiz.
- [ ] `.env` configura `/mnt/hd/Music/` e `SCAN_ON_STARTUP=true`.
- [ ] Scanner indexa os álbuns reais da Xandria e suporta faixas avulsas.
- [ ] SQLite persiste a biblioteca, playlists, histórico e eventos de scrobble.
- [ ] Sidebar compacta e painéis responsivos; sem cabeçalho “Navegação Vim”.
- [ ] `/` pesquisa globalmente; `:` executa comandos; `hjkl` e atalhos funcionam por contexto.
- [ ] mpv reproduz músicas locais com fila e controles.
- [ ] Capas aparecem quando disponíveis e o terminal suporta imagens, com fallback adequado.
- [ ] Token ListenBrainz é lido do `.env` privado sem ser exposto.
- [ ] Scrobbles elegíveis são persistidos e enviados sem bloquear o player.
- [ ] Projeto passa nos testes e preserva `prototipo/` como referência.

## 12. Orientações ao agente implementador

1. **Começar pela Fase 0**, apresentar auditoria breve do protótipo e plano de migração antes de alterações amplas.
2. Reutilizar código existente quando tecnicamente correto; não copiar dependências de Subsonic desnecessariamente.
3. Trabalhar na raiz; não reescrever `prototipo/` nem remover o executável `music` existente sem inspecioná-lo.
4. Manter mudanças pequenas, testáveis e documentadas; executar testes por fase.
5. Não criar abstrações especulativas para funcionalidades fora do escopo.
6. Não inserir token real em código, testes, logs, commits ou exemplos.
