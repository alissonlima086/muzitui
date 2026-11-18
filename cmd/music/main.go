package main

import (
	"flag"
	"fmt"
	"os"

	"charm.land/bubbletea/v2"

	"music/internal/app"
	"music/internal/tui"
)

const Version = "1.0.0-mvp"

func main() {
	envPath := flag.String("env", "", "Caminho alternativo para o arquivo .env de configuração")
	showVersion := flag.Bool("version", false, "Exibir versão da aplicação")
	flag.BoolVar(showVersion, "v", false, "Exibir versão da aplicação (abreviação)")

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Uso: music [opções]\n\n")
		fmt.Fprintf(os.Stderr, "Reprodutor de música local no terminal (TUI) com mpv e scrobbling para ListenBrainz.\n\n")
		fmt.Fprintf(os.Stderr, "Opções:\n")
		flag.PrintDefaults()
	}

	flag.Parse()

	if *showVersion {
		fmt.Printf("music %s — Local Music Player TUI\n", Version)
		os.Exit(0)
	}

	// Inicializa o aplicativo oficial e seus subsistemas
	application, err := app.NewApp(*envPath)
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
