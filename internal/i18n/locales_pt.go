package i18n

var ptMessages = Messages{
	// Sidebar Categories
	CatArtists:    "Artistas",
	CatAlbums:     "Álbuns",
	CatTracks:     "Todas as Faixas",
	CatSingles:    "Singles",
	CatPlaylists:  "Playlists",
	CatFavorites:  "Favoritos",
	CatMostPlayed: "Mais Tocadas",
	CatQueue:      "Fila de Reprodução",

	// Header & Panels
	AppTitle:          "MuziTUI",
	LibraryHeader:     "── BIBLIOTECA ──",
	StartingPlayer:    "Iniciando player de música...",
	SearchResults:     "Resultados da Busca (%d)",
	TracksHeader:      "\n── Faixas (%d) ──────────────────────────",
	YearLabel:         "Ano: %d",
	DurationLabel:     "Duração: %s",
	EmptyArtists:      "Nenhum artista na biblioteca. Pressione :rescan para indexar.",
	EmptyAlbums:       "Nenhum álbum encontrado.",
	EmptyTracks:       "Nenhuma faixa encontrada.",
	EmptyPlaylists:    "Nenhuma playlist criada.",
	EmptyMostPlayed:   "Nenhuma música reproduzida ainda.",
	EmptyFavTracks:    "Nenhuma música favorita ainda. Pressione f em uma música para favoritar.",
	EmptyFavAlbums:    "Nenhum álbum favorito ainda. Pressione f em um álbum para favoritar.",
	EmptyFavArtists:   "Nenhum artista favorito ainda. Pressione f em um artista para favoritar.",
	FavSectionTracks:  "Músicas",
	FavSectionAlbums:  "Álbuns",
	FavSectionArtists: "Artistas",
	VariousArtists:    "Vários Artistas",

	// Entity Labels & Tags
	TagArtist:     "[ARTISTA]",
	TagAlbum:      "[ÁLBUM]",
	TagTrack:      "[FAIXA]",
	TagPlaylist:   "[PLAYLIST]",
	LabelArtist:   "Artista",
	LabelAlbum:    "Álbum",
	LabelTrack:    "Faixa",
	LabelPlaylist: "Playlist",

	// Card Box & Cover
	CardAlbumLabel:  "Álbum:",
	CardArtistLabel: "Artista:",
	CardInfoLabel:   "Info:",
	CardYearLabel:   "Ano: %d",
	CardMetaText:    "Faixas: %d • Duração: %s",
	CardHintsFull:   "[Enter] Tocar álbum  [a] Adicionar à fila  [F] Favorito  [h/q] Voltar",
	CardHintsShort:  "[Enter] Tocar  [a] Fila  [F] Fav  [h] Voltar",

	// Player Bar
	PlayingTag:      "▶ TOCANDO",
	PausedTag:       "⏸ PAUSADO",
	StoppedTag:      "■ PARADO",
	NoTrackPlaying:  "Nenhuma música em reprodução",
	VolLabel:        "Vol: %d%%",
	VolMuted:        "Vol: MUDO (%d%%)",
	QueueCount:      "Fila: %d/%d",
	QueueEmpty:      "Fila: vazia",
	RepeatTrack:     " | [Rep: Faixa]",
	RepeatAll:       " | [Rep: Todas]",
	ShuffleTag:      " | [Aleatório]",
	FooterShortcuts: "Atalhos: [p] Play/Pause  [f] Favorito  [L] Loop  [s] Configurações  [Ctrl+B] Sidebar  [?] Ajuda",

	// Input Prompts
	SearchPrompt:     "/ Pesquisar: ",
	SearchHints:      "[Enter: fixar | Esc: limpar]",
	CommandPrompt:    ": Comandos: ",
	CommandHints:     "  [Tab: completar | ↑/↓: selecionar | Enter: executar | Esc: cancelar]",
	CommandListTitle: "COMANDOS DISPONÍVEIS",
	CmdDescQuit:      "Sair da aplicação", CmdDescHelp: "Abrir atalhos e ajuda",
	CmdDescSettings: "Abrir as configurações", CmdDescRescan: "Varrer novamente a biblioteca",
	CmdDescQueue: "Abrir a fila de reprodução", CmdDescTop: "Mostrar as faixas mais tocadas",
	CmdDescMute: "Mutar ou desmutar o áudio", CmdDescClear: "Limpar a fila de reprodução",
	CmdDescRepeat: "Alterar o modo de repetição", CmdDescShuffle: "Ativar ou desativar o modo aleatório",
	CmdDescLB: "Mostrar as opções do ListenBrainz", CmdDescLBStatus: "Mostrar conexão e diagnóstico de envios",
	CmdDescLBSync: "Sincronizar scrobbles pendentes", CmdDescLBRetry: "Tentar novamente os scrobbles com falha",
	CmdDescLBUnlock: "Desbloquear cofre do ListenBrainz", CmdDescUnlock: "Desbloquear cofre do ListenBrainz",
	CmdDescOffset: "Ajustar o tempo das letras em milissegundos", CmdDescLanguage: "Alterar o idioma da interface",
	CmdDescPlaylist: "Criar e gerenciar playlists", CmdDescNotifications: "Abrir histórico de notificações",

	// Status & Notifications
	StatusReady:        "Pronto",
	StatusScanning:     "Varrendo biblioteca...",
	StatusScanCount:    "%d músicas",
	ManualScanStarted:  "Iniciando varredura manual...",
	QueueCleared:       "Fila limpa",
	LoopTrackEnabled:   "Loop da faixa ativado",
	LoopTrackDisabled:  "Loop da faixa desativado",
	RepeatModeChanged:  "Modo de repetição alterado",
	ShuffleModeChanged: "Modo aleatório alterado",
	AudioMuted:         "Áudio mutado",
	AudioUnmuted:       "Áudio desmutado (%d%%)",
	NowPlaying:         "Reproduzindo: %s",
	PlayerError:        "Erro no player: %s",
	TrackUnavailable:   "Faixa indisponível (arquivo não encontrado): %s",
	TagUnavailable:     "[OFFLINE]",
	AddedToQueue:       "Adicionado à fila: %s",
	AlbumAddedToQueue:  "Álbum '%s' adicionado à fila",
	FavAdded:           "Adicionado aos favoritos: %s",
	FavRemoved:         "Removido dos favoritos: %s",
	FavAlbumAdded:      "Álbum adicionado aos favoritos: %s",
	FavAlbumRemoved:    "Álbum removido dos favoritos: %s",
	FavArtistAdded:     "Artista adicionado aos favoritos: %s",
	FavArtistRemoved:   "Artista removido dos favoritos: %s",
	OffsetAdjusted:     "Offset das legendas ajustado para: %+.0fms",
	OffsetCurrent:      "Offset das legendas atual: %+.0fms (uso: :offset <ms>)",
	LangAdjusted:       "Idioma ajustado para: %s",
	LangCurrent:        "Idioma atual: %s (uso: :lang [en|pt])",
	UnknownCommand:     "Comando desconhecido: :%s (digite :help)",
	ListenBrainzUsage:  "Uso: :listenbrainz [status | sync | retry | unlock]",
	ListenBrainzSync:   "Sincronizando ListenBrainz...",
	ListenBrainzRetry:  "Reiniciando %d scrobbles com falha...",
	ListenBrainzNoFail: "Nenhum scrobble com falha para reiniciar",
	PlaylistUsage:      "Uso: :playlist create <nome> | add <nome> | rename <nome> | remove | delete",
	PlaylistCreated:    "Playlist criada: %s", PlaylistRenamed: "Playlist renomeada: %s", PlaylistDeleted: "Playlist excluída: %s",
	PlaylistTrackAdded: "'%s' adicionada à playlist '%s'", PlaylistTrackRemoved: "'%s' removida da playlist '%s'",
	PlaylistNeedTrack: "Selecione uma faixa primeiro", PlaylistNeedOpen: "Abra uma playlist primeiro", OperationError: "Erro: %v",
	NotificationsTitle: "NOTIFICAÇÕES", NotificationsEmpty: "Nenhuma notificação ainda",
	TerminalTooSmall: "Terminal pequeno demais", TerminalSizeHint: "Redimensione para pelo menos 50x12 • q sai • ? abre ajuda",
	PlayerUnavailable: "Player indisponível: %v", PlayerUnavailableSimple: "Player indisponível", LBSecretUnavailable: "ListenBrainz indisponível: não foi possível abrir o cofre do token",
	LBVaultLocked:         "ListenBrainz bloqueado — use :unlock ou Configurações",
	LBVaultOriginMismatch: "ListenBrainz pausado: a URL da API mudou em relação à origem autorizada para o token",
	LBVaultUnlocked:       "Cofre do ListenBrainz desbloqueado", LBVaultNotLocked: "O cofre do ListenBrainz não está bloqueado",
	LBCacheCleanupPending: "Aviso: não foi possível remover a chave antiga do keyring do sistema; remova manualmente se necessário",
	ScanCanceled:          "Varredura cancelada", ScanFailed: "Falha na varredura: %v",
	ScanComplete:            "Scan concluído: %d arquivos, %d novos, %d atualizados, %d movidos, %d ignorados, %d erros",
	ListenBrainzUnavailable: "ListenBrainz indisponível",
	ListenBrainzStatus:      "ListenBrainz: %s | pendentes: %d", LBStateDisabled: "desativado", LBStateLocked: "bloqueado", LBStateValidating: "validando",
	LBStateOnline: "conectado", LBStateOffline: "offline", LBStateInvalid: "token inválido",

	UnlockTitle: "DESBLOQUEAR COFRE LISTENBRAINZ", UnlockPrompt: "Digite a senha do cofre para ativar o scrobbling nesta sessão.",
	UnlockHint: "Enter desbloquear • Esc continuar sem ListenBrainz", Unlocking: "Desbloqueando cofre...",
	UnlockInvalidPass: "Senha incorreta. Tente novamente ou pressione Esc.", UnlockSkipped: "ListenBrainz pausado — use :unlock quando quiser desbloquear",
	UnlockPassLabel: "Senha:",

	SettingsTitle: "CONFIGURAÇÕES", SettingsHint: "↑/↓ navegar • Enter editar • Ctrl+S salvar • Esc voltar",
	SettingsPageLibrary: "Biblioteca", SettingsPageAdvanced: "Avançado", SettingsEncryptedLocal: "cofre protegido por senha",
	SettingsVaultLocked:         "bloqueado — :unlock ou informe novo token",
	SettingsVaultOriginMismatch: "origem alterada — reautorize informando o token", SettingsVaultMissing: "cofre ausente — informe token e senha",
	SettingsNotConfigured: "(não configurado)", SettingsRemove: "(remover)", SettingsSave: " Salvar ", SettingsCancel: " Cancelar ", SettingsDiscard: " Descartar ",
	SettingsErrorPrefix: "Erro: ", SettingsSaved: "Configurações salvas", SettingsSavedRestart: "Configurações salvas; reinicie para aplicar as alterações pendentes", SettingsTextRejected: "Este campo não aceita texto",
	SettingsUnsaved: "● Alterações não salvas", SettingsDiscardConfirm: "Há alterações não salvas — pressione Esc novamente para descartar",
	SettingsNoDirectories: "(nenhuma pasta configurada)", SettingsDirectoryActions: "[a] Adicionar   [d] Remover   [b] Navegar",
	SettingsTestConnection: " Testar conexão ", SettingsTesting: "Testando conexão...", SettingsTestSuccess: "Conectado como %s", SettingsTestFailure: "Falha na conexão: %v",
	SettingsPendingRestart: "Será aplicado após reiniciar",
	SettingsBrowseHint:     "Navegador de pastas • Enter abrir • s selecionar atual • Backspace subir • Esc cancelar",
	SettingsBrowseEmpty:    "(sem subpastas)", SettingsBrowseError: "Não foi possível abrir a pasta: %v",
	SettingsSelectDirectory: " Selecionar esta pasta ",
	SettingsMusicDirs:       "Pastas de músicas", SettingsScanStartup: "Varrer ao iniciar", SettingsDefaultVolume: "Volume padrão",
	SettingsLanguage: "Idioma (pt/en)", SettingsLyricsOffset: "Atraso das letras (ms)", SettingsMPRIS: "MPRIS (reiniciar)",
	SettingsLBEnabled: "Ativar ListenBrainz", SettingsLBAPI: "API do ListenBrainz", SettingsLBKeyringCache: "Usar cache do keyring do sistema", SettingsLBToken: "Token do ListenBrainz",
	SettingsLBPassphrase: "Senha do cofre (mín. 8 caracteres)", SettingsLBPassphraseConfirm: "Confirmar senha do cofre",
	SettingsPassphraseHint: "(obrigatória ao definir token)", SettingsPassphraseOptional: "(deixe vazio para manter atual)",
	SettingsMPVPath: "Executável mpv (reiniciar)", SettingsDatabasePath: "Banco de dados (reiniciar)",
	SettingsErrRequiredDir: "Informe ao menos uma pasta de músicas", SettingsErrInvalidDir: "Pasta de músicas inválida: %s",
	SettingsErrVolume: "Volume inválido", SettingsErrVolumeRange: "O volume deve estar entre 0 e 100",
	SettingsErrLyrics: "Atraso das letras inválido", SettingsErrLBURL: "URL da API ListenBrainz inválida",
	SettingsErrLBHTTPS: "A API ListenBrainz deve usar HTTPS", SettingsErrLBToken: "Informe um token para ativar o ListenBrainz",
	SettingsErrLBInvalid: "Token ListenBrainz inválido ou serviço indisponível", SettingsErrLBOriginMismatch: "Origem da API diferente da autorizada; informe o token novamente para autorizar a nova origem",
	SettingsErrPassRequired: "Defina uma senha para proteger o cofre do token",
	SettingsErrPassWeak:     "A senha do cofre deve ter pelo menos 8 caracteres", SettingsErrPassMismatch: "As senhas do cofre não conferem",
	SettingsErrVaultLocked: "Desbloqueie o cofre (:unlock) antes de executar esta ação", SettingsErrInsecureVaultDir: "Diretório do cofre possui permissões inseguras ou caminho inválido",
	SettingsErrEncrypt: "Não foi possível criptografar o token localmente",
	SettingsErrGeneric: "Não foi possível salvar as configurações",

	// Meta Formatting
	ArtistMetaFormat: "(%d álbuns, %d faixas)",
	AlbumMetaFormat:  "%s (%d faixas)",
	PlaylistMeta:     "(%d faixas)",

	// Help Modal Window
	HelpTitle: "ATALHOS & COMANDOS",
	HelpModalText: `
   Navegação
   ─────────
   j / ↓            Mover seleção para baixo
   k / ↑            Mover seleção para cima
   h / Esc / ←      Voltar de nível / focar sidebar
   l / Enter / →    Entrar no item selecionado / tocar
   gg / G           Ir para o primeiro / último item da lista
   Tab              Alternar foco entre Sidebar e Conteúdo Principal
   Ctrl+B           Ocultar ou exibir Sidebar lateral

   Reprodução & Controles
   ──────────────────────
   p / Space        Pausar ou retomar reprodução
   f                Favoritar / desfavoritar item selecionado (faixa, álbum, artista)
   F                Favoritar / desfavoritar álbum ou artista aberto
   L                Alternar loop da faixa atual
   Ctrl+M           Mutar ou desmutar áudio
   a                Adicionar faixa selecionada (ou álbum) à fila
   n / N            Próxima / anterior faixa
   → / ←            Avançar / retroceder 5 segundos
   + / -            Aumentar / diminuir volume (ou scroll no player)

	   Modos & Comandos
	   ────────────────
	   s                Abrir configurações (:settings ou :config)
	   /                Pesquisar biblioteca em tempo real
	   :                Entrar no modo de comandos (:q, :help, :rescan, :top, :mute, :clear,
	                     :settings, :repeat, :shuffle, :offset, :lang, :listenbrainz status)
   ?                Exibir ou fechar esta janela de ajuda
   q                Voltar nível ou sair da aplicação
   Mouse            Clique para selecionar, duplo clique para tocar,
                    scroll para rolar listas e volume, seek na barra
`,
	HelpModalFooter: "[ Pressione ?, q ou Enter para fechar ]",
}
