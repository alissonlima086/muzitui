package main

import (
	"flag"
	"fmt"
	"os"

	"charm.land/bubbletea/v2"

	"music/internal/app"
	"music/internal/tui"
)

const (
	Version = "0.1.0-prototype"
)

func main() {
	configPath := flag.String("config", "", "Caminho alternativo para o arquivo de configuração TOML")
	showVersion := flag.Bool("version", false, "Exibir versão da aplicação")
	flag.BoolVar(showVersion, "v", false, "Exibir versão da aplicação (abreviação)")

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Uso: music [opções]\n\n")
		fmt.Fprintf(os.Stderr, "Cliente Subsonic interativo no terminal (TUI) com reprodução via mpv.\n\n")
		fmt.Fprintf(os.Stderr, "Opções:\n")
		flag.PrintDefaults()
	}

	flag.Parse()

	if *showVersion {
		fmt.Printf("music %s — Cliente Subsonic TUI\n", Version)
		os.Exit(0)
	}

	// Inicializa os serviços da aplicação
	application, err := app.NewApp(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erro ao iniciar o aplicativo: %v\n", err)
		os.Exit(1)
	}
	defer application.Close()

	// Inicializa a interface Bubble Tea v2
	model := tui.New(application)
	p := tea.NewProgram(model)

	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Erro durante a execução da interface: %v\n", err)
		os.Exit(1)
	}
}
