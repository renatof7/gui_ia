package perfil

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErroConfigLocalCorrompida indica que o arquivo local.json é inválido.
var ErroConfigLocalCorrompida = errors.New("arquivo local.json corrompido")

// ConfigLocal define os parâmetros para inicialização do llama-server.
type ConfigLocal struct {
	Modelo   string `json:"modelo"`
	Contexto int    `json:"contexto"`
	Porta    int    `json:"porta"`
	Host     string `json:"host"`
	Threads  int    `json:"threads"`
}

// CaminhoConfigLocal retorna o caminho relativo/absoluto para config/local.json.
func CaminhoConfigLocal() string {
	return filepath.Join(Raiz(), "config", "local.json")
}

// CarregarConfigLocal lê as configurações do servidor local. Se não existir, retorna valores padrão.
func CarregarConfigLocal() (*ConfigLocal, error) {
	caminho := CaminhoConfigLocal()

	dados, err := os.ReadFile(caminho)
	if err != nil {
		if os.IsNotExist(err) {
			// Valores padrão se o arquivo não existir
			return &ConfigLocal{
				Modelo:   "models/modelo.gguf",
				Contexto: 4096,
				Porta:    8080,
				Host:     "127.0.0.1",
				Threads:  4,
			}, nil
		}
		return nil, fmt.Errorf("erro ao ler %s: %w", caminho, err)
	}

	if len(dados) == 0 {
		return nil, fmt.Errorf("%w: arquivo %s está vazio", ErroConfigLocalCorrompida, caminho)
	}

	var cfg ConfigLocal
	if err := json.Unmarshal(dados, &cfg); err != nil {
		return nil, fmt.Errorf("%w: JSON inválido em %s (%v)", ErroConfigLocalCorrompida, caminho, err)
	}

	if cfg.Porta <= 0 {
		cfg.Porta = 8080
	}
	if cfg.Host == "" {
		cfg.Host = "127.0.0.1"
	}
	if cfg.Contexto <= 0 {
		cfg.Contexto = 4096
	}

	return &cfg, nil
}
