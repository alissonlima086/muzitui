package main

import (
	"flag"
	"fmt"
	"os"

	"charm.land/bubbletea/v2"

	"music/internal/app"
	"music/internal/tui"
)

var (
	Version   = "dev"
	Commit    = "none"
	BuildDate = "unknown"
)

func main() {
	configPath := flag.String("config", "", "Caminho alternativo para config.toml")
	showVersion := flag.Bool("version", false, "Exibir versão da aplicação")
	flag.BoolVar(showVersion, "v", false, "Exibir versão da aplicação (abreviação)")

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Uso: muzitui [opções]\n\n")
		fmt.Fprintf(os.Stderr, "Reprodutor de música local no terminal (TUI) com mpv e scrobbling para ListenBrainz.\n\n")
		fmt.Fprintf(os.Stderr, "Opções:\n")
		flag.PrintDefaults()
	}

	flag.Parse()

	if *showVersion {
		fmt.Printf("muzitui %s (commit %s, build %s)\n", Version, Commit, BuildDate)
		os.Exit(0)
	}

	if err := hardenProcess(); err != nil {
		fmt.Fprintf(os.Stderr, "Aviso: não foi possível aplicar PR_SET_DUMPABLE=0: %v\n", err)
	}

	// Inicializa o aplicativo oficial e seus subsistemas
	defer tui.ClearTerminalCover()
	application, err := app.NewApp(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erro ao iniciar o aplicativo: %v\n", err)
		os.Exit(1)
	}
	defer application.Close()

	// Inicia a TUI com Bubble Tea v2
	model := tui.New(application)
	p := tea.NewProgram(model)

	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Erro durante a execução da interface: %v\n", err)
		os.Exit(1)
	}
}
