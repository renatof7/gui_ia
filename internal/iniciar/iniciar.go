package iniciar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"ssdai/internal/perfil"
)

// Constante com timeout padrão para teste de conectividade
const TimeoutTesteConexao = 2 * time.Second

// GerenciadorProcesso controla o ciclo de vida do llama-server.
type GerenciadorProcesso struct {
	cmd      *exec.Cmd
	iniciado bool
}

// TestarInternet verifica a conectividade com a internet através de uma tentativa rápida
// de conexão TCP com DNS públicos conhecidos.
func TestarInternet() bool {
	alvos := []string{"1.1.1.1:53", "8.8.8.8:53"}
	for _, alvo := range alvos {
		conn, err := net.DialTimeout("tcp", alvo, TimeoutTesteConexao)
		if err == nil {
			_ = conn.Close()
			return true
		}
	}
	return false
}

// VerificarHealthLlamaServer testa se o endpoint /health do llama-server responde com 200 OK.
func VerificarHealthLlamaServer(client *http.Client, host string, porta int) bool {
	if client == nil {
		client = &http.Client{Timeout: 1 * time.Second}
	}

	url := fmt.Sprintf("http://%s:%d/health", host, porta)
	resp, err := client.Get(url)
	if err != nil {
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		var status struct {
			Status string `json:"status"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&status); err == nil {
			return status.Status == "ok"
		}
		return true
	}

	return false
}

// IniciarLlamaServerSeNecessario checa se o llama-server já está no ar; se não estiver,
// inicia bin\llama-server.exe como processo filho com os parâmetros de config\local.json
// e aguarda até que o endpoint de health reporte "ok".
func IniciarLlamaServerSeNecessario(ctx context.Context, client *http.Client) (*GerenciadorProcesso, error) {
	cfg, err := perfil.CarregarConfigLocal()
	if err != nil {
		return nil, fmt.Errorf("falha ao carregar configuração local: %w", err)
	}

	// 1. Testa se já está em execução
	if VerificarHealthLlamaServer(client, cfg.Host, cfg.Porta) {
		return &GerenciadorProcesso{iniciado: false}, nil
	}

	// 2. Localiza o executável bin\llama-server.exe
	caminhoBin := filepath.Join(perfil.Raiz(), "bin", "llama-server.exe")
	if _, err := os.Stat(caminhoBin); err != nil {
		// Se não tiver extensão .exe (ex: Linux) ou se estiver em outro diretório
		caminhoBinAlt := filepath.Join(perfil.Raiz(), "bin", "llama-server")
		if _, errAlt := os.Stat(caminhoBinAlt); errAlt == nil {
			caminhoBin = caminhoBinAlt
		} else {
			return nil, fmt.Errorf("binário do llama-server não encontrado em %s: %w", caminhoBin, err)
		}
	}

	// Caminho do modelo relativo à raiz
	caminhoModelo := cfg.Modelo
	if !filepath.IsAbs(caminhoModelo) {
		caminhoModelo = filepath.Join(perfil.Raiz(), caminhoModelo)
	}

	args := []string{
		"-m", caminhoModelo,
		"-c", strconv.Itoa(cfg.Contexto),
		"--port", strconv.Itoa(cfg.Porta),
		"--host", cfg.Host,
		"--jinja",
	}
	if cfg.Threads > 0 {
		args = append(args, "-t", strconv.Itoa(cfg.Threads))
	}

	fmt.Printf("Iniciando %s com modelo %s...\n", filepath.Base(caminhoBin), filepath.Base(caminhoModelo))

	cmd := exec.CommandContext(ctx, caminhoBin, args...)
	cmd.Dir = perfil.Raiz()
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("falha ao iniciar processo %s: %w", caminhoBin, err)
	}

	gerenciador := &GerenciadorProcesso{
		cmd:      cmd,
		iniciado: true,
	}

	// 3. Aguarda o servidor ficar pronto (health check com polling rápido)
	fmt.Print("Aguardando carregamento do modelo no llama-server")
	pronto := false
	tentativasMax := 120 // até 60 segundos (500ms por ciclo)

	for i := 0; i < tentativasMax; i++ {
		select {
		case <-ctx.Done():
			gerenciador.Encerrar()
			return nil, ctx.Err()
		default:
		}

		if VerificarHealthLlamaServer(client, cfg.Host, cfg.Porta) {
			pronto = true
			break
		}

		fmt.Print(".")
		time.Sleep(500 * time.Millisecond)
	}
	fmt.Println()

	if !pronto {
		gerenciador.Encerrar()
		return nil, fmt.Errorf("tempo limite excedido aguardando inicialização do llama-server em %s:%d", cfg.Host, cfg.Porta)
	}

	fmt.Println("llama-server pronto e respondendo!")
	return gerenciador, nil
}

// Encerrar finaliza o processo do llama-server se tiver sido iniciado por este CLI.
func (g *GerenciadorProcesso) Encerrar() {
	if g == nil || !g.iniciado || g.cmd == nil || g.cmd.Process == nil {
		return
	}

	fmt.Println("\nEncerrando processo do llama-server...")
	_ = g.cmd.Process.Kill()
	_ = g.cmd.Wait()
	g.iniciado = false
}

// IniciarOpenCode invoca o executável do OpenCode com os parâmetros e variáveis de ambiente
// do provedor selecionado (Local ou Groq).
func IniciarOpenCode(ctx context.Context, modo string, modelo string) error {
	// Localiza o executável opencode
	caminhoOpenCode := filepath.Join(perfil.Raiz(), "bin", "opencode.exe")
	if _, err := os.Stat(caminhoOpenCode); err != nil {
		// Tenta encontrar no PATH do sistema
		if pathLook, errLook := exec.LookPath("opencode"); errLook == nil {
			caminhoOpenCode = pathLook
		} else {
			return fmt.Errorf("executável do opencode não encontrado em bin\\opencode.exe nem no PATH do sistema: %w", err)
		}
	}

	var baseURL, apiKey string
	if modo == "LOCAL" {
		cfg, _ := perfil.CarregarConfigLocal()
		porta := 8080
		host := "127.0.0.1"
		if cfg != nil {
			porta = cfg.Porta
			host = cfg.Host
		}
		baseURL = fmt.Sprintf("http://%s:%d/v1", host, porta)
		apiKey = "local"
	} else {
		// Modo Groq
		apiKey = os.Getenv("GROQ_API_KEY")
		if apiKey == "" {
			return errors.New("chave GROQ_API_KEY ausente: defina a variável de ambiente para usar o modo Groq")
		}
		baseURL = "https://api.groq.com/openai/v1"
	}

	cmd := exec.CommandContext(ctx, caminhoOpenCode)
	cmd.Dir = perfil.Raiz()
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	// Repassa o ambiente atual incrementado com as variáveis de conexão com o provedor
	env := os.Environ()
	env = append(env, "OPENAI_BASE_URL="+baseURL)
	env = append(env, "OPENAI_API_KEY="+apiKey)
	if modelo != "" {
		env = append(env, "OPENAI_MODEL="+modelo)
	}
	if modo == "GROQ" {
		env = append(env, "GROQ_API_KEY="+apiKey)
	}
	cmd.Env = env

	fmt.Printf("\n=== Iniciando OpenCode no modo %s ===\n", modo)
	fmt.Printf("Provedor: %s | Modelo: %s\n\n", baseURL, modelo)

	return cmd.Run()
}
