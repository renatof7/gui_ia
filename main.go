package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"ssdai/internal/calibrar"
	"ssdai/internal/estimar"
	"ssdai/internal/iniciar"
	"ssdai/internal/perfil"
)

func main() {
	if err := executar(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "Erro: %v\n", err)
		os.Exit(1)
	}
}

// executar processa os argumentos de linha de comando e despacha para os subcomandos.
func executar(args []string) error {
	// Filtra a flag global --debug se estiver presente antes ou depois do comando
	debug := false
	var argsFiltrados []string
	for _, arg := range args {
		if arg == "--debug" || arg == "-debug" {
			debug = true
		} else {
			argsFiltrados = append(argsFiltrados, arg)
		}
	}

	if len(argsFiltrados) == 0 {
		mostrarAjuda()
		return nil
	}

	comando := argsFiltrados[0]
	subArgs := argsFiltrados[1:]

	switch comando {
	case "calibrar":
		return executarCalibrar(subArgs, debug)
	case "estimar":
		return executarEstimar(subArgs, debug)
	case "iniciar":
		return executarIniciar(subArgs, debug)
	case "ajuda", "-h", "--help":
		mostrarAjuda()
		return nil
	default:
		return fmt.Errorf("comando desconhecido: %q. Execute 'ssdai ajuda' para ver as opções", comando)
	}
}

func mostrarAjuda() {
	fmt.Println("ssdai - Assistente Portátil de Inferência (Local vs Groq)")
	fmt.Println()
	fmt.Println("Uso:")
	fmt.Println("  ssdai calibrar [opções]   Mede a velocidade do llama-server e da Groq")
	fmt.Println("  ssdai estimar [opções]    Estima o tempo de uma tarefa em cada modo")
	fmt.Println("  ssdai iniciar [opções]    Abre menu de decisão e executa o OpenCode")
	fmt.Println("  ssdai ajuda               Exibe esta mensagem de ajuda")
	fmt.Println()
	fmt.Println("Opções de calibração:")
	fmt.Println("  --tamanhos N,N,N          Mede múltiplos contextos (ex: 1000,4000,8000)")
	fmt.Println("  --modelo-local NOME       Modelo no llama-server")
	fmt.Println("  --modelo-groq NOME        Modelo na Groq")
	fmt.Println()
	fmt.Println("Opções de iniciar:")
	fmt.Println("  --prompt N                Tokens estimados de prompt (padrão: 1000)")
	fmt.Println("  --saida N                 Tokens estimados de saída (padrão: 300)")
	fmt.Println("  --rodadas N               Número de rodadas iterativas (padrão: 1)")
	fmt.Println("  --modo local|groq         Escolhe diretamente o provedor sem menu")
	fmt.Println()
	fmt.Println("Opções globais:")
	fmt.Println("  --debug                   Imprime informações detalhadas e respostas brutas das APIs")
	fmt.Println()
	fmt.Println("Exemplos:")
	fmt.Println("  ssdai calibrar --tamanhos 1000,4000,8000")
	fmt.Println("  ssdai estimar --prompt 2500 --saida 500 --rodadas 3")
	fmt.Println("  ssdai iniciar --prompt 2000")
}

func executarCalibrar(args []string, debugGlobal bool) error {
	fs := flag.NewFlagSet("calibrar", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	debug := fs.Bool("debug", debugGlobal, "Ativa modo de depuração detalhado")
	modeloLocal := fs.String("modelo-local", calibrar.PadraoModeloLocal, "Nome do modelo local em uso no llama-server")
	modeloGroq := fs.String("modelo-groq", calibrar.PadraoModeloGroq, "Nome do modelo a ser usado na API Groq")
	urlLocal := fs.String("url-local", calibrar.PadraoURLLocal, "URL base do llama-server")
	urlGroq := fs.String("url-groq", calibrar.PadraoURLGroq, "URL da API Groq")
	tamPrompt := fs.Int("prompt", 200, "Quantidade estimada de tokens de prompt para teste")
	tamanhosStr := fs.String("tamanhos", "", "Lista de tamanhos de contexto separados por vírgula (ex: 1000,4000,8000)")
	tamSaida := fs.Int("saida", 64, "Quantidade de tokens de saída para teste")

	if err := fs.Parse(args); err != nil {
		return err
	}

	var tamanhos []int
	if *tamanhosStr != "" {
		partes := strings.Split(*tamanhosStr, ",")
		for _, p := range partes {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			val, err := strconv.Atoi(p)
			if err != nil || val <= 0 {
				return fmt.Errorf("tamanho de contexto inválido: %q (deve ser um número inteiro positivo)", p)
			}
			tamanhos = append(tamanhos, val)
		}
	}

	opts := calibrar.OpcoesCalibracao{
		URLLocal:      *urlLocal,
		URLGroq:       *urlGroq,
		ModeloLocal:   *modeloLocal,
		ModeloGroq:    *modeloGroq,
		TamanhoPrompt: *tamPrompt,
		Tamanhos:      tamanhos,
		TokensSaida:   *tamSaida,
		Debug:         *debug || debugGlobal,
	}

	p, err := calibrar.ExecutarCalibracao(context.Background(), opts)
	if err != nil {
		return err
	}

	fmt.Println("\nCalibração concluída com sucesso!")
	fmt.Printf("Perfil salvo em: %s\n", perfil.CaminhoPerfil())
	if len(p.Pontos) > 1 {
		fmt.Printf("Pontos calibrados (%d contextos):\n", len(p.Pontos))
		for _, pt := range p.Pontos {
			fmt.Printf("  Contexto %5d tok | Local: %5.1f prompt, %4.1f gen | Groq: %6.1f prompt, %5.1f gen (tok/s)\n",
				pt.TamanhoContexto, pt.LocalPromptTokensSec, pt.LocalGenTokensSec, pt.GroqPromptTokensSec, pt.GroqGenTokensSec)
		}
	} else {
		fmt.Printf("Local:  Prompt=%.1f tok/s | Geração=%.1f tok/s\n", p.LocalPromptTokensSec, p.LocalGenTokensSec)
		fmt.Printf("Groq:   Prompt=%.1f tok/s | Geração=%.1f tok/s\n", p.GroqPromptTokensSec, p.GroqGenTokensSec)
	}

	return nil
}

func executarEstimar(args []string, debugGlobal bool) error {
	fs := flag.NewFlagSet("estimar", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	promptTokens := fs.Int("prompt", 1000, "Tokens estimados de prompt (entrada)")
	genTokens := fs.Int("saida", 300, "Tokens estimados de resposta (saída)")
	rodadas := fs.Int("rodadas", 1, "Número de rodadas/interações com o modelo")
	_ = fs.Bool("debug", debugGlobal, "Ativa depuração")

	if err := fs.Parse(args); err != nil {
		return err
	}

	p, err := perfil.Carregar()
	if err != nil {
		return err
	}

	resultado, err := estimar.Comparar(p, *promptTokens, *genTokens, *rodadas)
	if err != nil {
		return err
	}

	fmt.Println("=== ESTIMATIVA DE TEMPO ===")
	if resultado.Interpolado {
		fmt.Printf("Contexto de entrada: %d tokens (interpolado) | Saída: %d tokens | Rodadas: %d\n\n", resultado.PromptTokens, resultado.GenTokens, resultado.Rodadas)
	} else {
		fmt.Printf("Contexto de entrada: %d tokens | Saída: %d tokens | Rodadas: %d\n\n", resultado.PromptTokens, resultado.GenTokens, resultado.Rodadas)
	}

	fmt.Printf("Modo LOCAL (%s):\n", p.ModeloLocal)
	fmt.Printf("  Tempo estimado: %s\n", estimar.Formatar(resultado.TempoLocal))
	fmt.Printf("  Velocidades:    Prompt=%.1f tok/s | Geração=%.1f tok/s\n\n", resultado.Velocidades.LocalPromptTokensSec, resultado.Velocidades.LocalGenTokensSec)

	fmt.Printf("Modo GROQ (%s):\n", p.ModeloGroq)
	if resultado.AvisoLimite != nil {
		fmt.Printf("  Tempo de inferência: %s\n", estimar.Formatar(resultado.TempoGroq))
		fmt.Printf("  Tempo de espera (limite): +%s\n", estimar.Formatar(resultado.AvisoLimite.TempoEspera))
		fmt.Printf("  Tempo total esperado:     %s\n", estimar.Formatar(resultado.TempoGroqTotal))
		fmt.Printf("  Aviso: %s\n", resultado.AvisoLimite.MensagemAviso)
	} else {
		fmt.Printf("  Tempo estimado: %s\n", estimar.Formatar(resultado.TempoGroq))
	}
	fmt.Printf("  Velocidades:    Prompt=%.1f tok/s | Geração=%.1f tok/s\n\n", resultado.Velocidades.GroqPromptTokensSec, resultado.Velocidades.GroqGenTokensSec)

	if resultado.DiferencaVezes > 1.0 {
		fmt.Printf("Decisão sugerida: %s (cerca de %.1fx mais rápido)\n", resultado.MaisRapido, resultado.DiferencaVezes)
	} else {
		fmt.Printf("Decisão sugerida: %s\n", resultado.MaisRapido)
	}

	return nil
}

func executarIniciar(args []string, debugGlobal bool) error {
	fs := flag.NewFlagSet("iniciar", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	promptTokens := fs.Int("prompt", 1000, "Tokens estimados de prompt (entrada)")
	genTokens := fs.Int("saida", 300, "Tokens estimados de resposta (saída)")
	rodadas := fs.Int("rodadas", 1, "Número de rodadas/interações com o modelo")
	modoEscolhido := fs.String("modo", "", "Escolhe o modo diretamente ('local' ou 'groq')")
	_ = fs.Bool("debug", debugGlobal, "Ativa modo depuração")

	if err := fs.Parse(args); err != nil {
		return err
	}

	p, err := perfil.Carregar()
	if err != nil {
		return err
	}

	// 1. Apresenta a estimativa antes de perguntar ao usuário
	resultado, err := estimar.Comparar(p, *promptTokens, *genTokens, *rodadas)
	if err != nil {
		return err
	}

	fmt.Println("=== ESTIMATIVA DA TAREFA ===")
	fmt.Printf("Contexto: %d tokens | Saída: %d tokens | Rodadas: %d\n\n", resultado.PromptTokens, resultado.GenTokens, resultado.Rodadas)
	fmt.Printf("  [1] LOCAL (%s): %s\n", p.ModeloLocal, estimar.Formatar(resultado.TempoLocal))

	if resultado.AvisoLimite != nil {
		fmt.Printf("  [2] GROQ  (%s): %s (+%s espera rate limit)\n", p.ModeloGroq, estimar.Formatar(resultado.TempoGroqTotal), estimar.Formatar(resultado.AvisoLimite.TempoEspera))
	} else {
		fmt.Printf("  [2] GROQ  (%s): %s\n", p.ModeloGroq, estimar.Formatar(resultado.TempoGroq))
	}

	if resultado.DiferencaVezes > 1.0 {
		fmt.Printf("\nSugestão: %s (cerca de %.1fx mais rápido)\n", resultado.MaisRapido, resultado.DiferencaVezes)
	}
	fmt.Println()

	// 2. Teste de conectividade com fallback automático
	temInternet := iniciar.TestarInternet()
	if !temInternet {
		fmt.Println("Aviso: Sem conexão com a internet detectada.")
		fmt.Println("-> Ativando fallback automático para modo LOCAL.")
		*modoEscolhido = "local"
	}

	// 3. Seleção do modo (interativa ou por flag)
	modo := strings.ToUpper(strings.TrimSpace(*modoEscolhido))
	if modo == "" {
		fmt.Print("Escolha o modo de execução: [1] Local  [2] Groq (Enter para sugerido): ")
		var entrada string
		_, _ = fmt.Scanln(&entrada)
		entrada = strings.TrimSpace(entrada)

		switch entrada {
		case "1", "local", "LOCAL":
			modo = "LOCAL"
		case "2", "groq", "GROQ":
			modo = "GROQ"
		case "":
			modo = resultado.MaisRapido
		default:
			return fmt.Errorf("opção inválida: %q", entrada)
		}
	}

	if modo == "1" {
		modo = "LOCAL"
	} else if modo == "2" {
		modo = "GROQ"
	}

	// 4. Execução do provedor selecionado
	ctx := context.Background()
	var procLlama *iniciar.GerenciadorProcesso

	if modo == "LOCAL" {
		// Se o llama-server não responder, inicia bin\llama-server.exe como filho
		gerenciador, err := iniciar.IniciarLlamaServerSeNecessario(ctx, nil)
		if err != nil {
			return fmt.Errorf("falha ao preparar llama-server local: %w", err)
		}
		procLlama = gerenciador
		defer procLlama.Encerrar()

		// Executa OpenCode apontando para localhost
		return iniciar.IniciarOpenCode(ctx, "LOCAL", p.ModeloLocal)
	} else if modo == "GROQ" {
		// Modo Groq: exige chave de API
		apiKey := os.Getenv("GROQ_API_KEY")
		if apiKey == "" {
			return fmt.Errorf("chave da API do Groq ausente: defina a variável de ambiente GROQ_API_KEY")
		}
		if !temInternet {
			return fmt.Errorf("impossível usar modo Groq sem acesso à internet")
		}

		return iniciar.IniciarOpenCode(ctx, "GROQ", p.ModeloGroq)
	}

	return fmt.Errorf("modo desconhecido: %s", modo)
}
