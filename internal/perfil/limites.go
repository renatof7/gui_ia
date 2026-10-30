package perfil

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErroLimitesCorrompido indica que o arquivo limites.json é inválido.
var ErroLimitesCorrompido = errors.New("arquivo de limites corrompido")

// LimiteModelo define os limites de uso para um modelo específico da Groq.
type LimiteModelo struct {
	RequisicoesPorMinuto int `json:"requisicoes_min"`
	TokensPorMinuto      int `json:"tokens_min"`
	RequisicoesPorDia    int `json:"requisicoes_dia"`
}

// Limites mapeia o nome do modelo para suas respectivas cotas.
type Limites struct {
	Modelos map[string]LimiteModelo `json:"modelos"`
}

// CaminhoLimites retorna o caminho para config/limites.json.
func CaminhoLimites() string {
	return filepath.Join(Raiz(), "config", "limites.json")
}

// SalvarLimites grava as configurações de limites de forma atômica (arquivo temporário + rename).
func SalvarLimites(l *Limites) error {
	if l == nil {
		return errors.New("limites não podem ser nulos")
	}

	caminho := CaminhoLimites()
	dir := filepath.Dir(caminho)

	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("falha ao criar pasta para limites %s: %w", dir, err)
	}

	tmpFile, err := os.CreateTemp(dir, "limites-*.tmp")
	if err != nil {
		return fmt.Errorf("falha ao criar arquivo temporário para limites: %w", err)
	}
	tmpName := tmpFile.Name()

	sucesso := false
	defer func() {
		if !sucesso {
			_ = os.Remove(tmpName)
		}
	}()

	dados, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("falha ao serializar limites: %w", err)
	}

	if _, err := tmpFile.Write(dados); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("falha ao escrever limites temporários: %w", err)
	}

	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("falha ao sincronizar limites: %w", err)
	}

	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("falha ao fechar temporário de limites: %w", err)
	}

	if err := os.Rename(tmpName, caminho); err != nil {
		return fmt.Errorf("falha ao renomear arquivo temporário para %s: %w", caminho, err)
	}

	sucesso = true
	return nil
}

// CarregarLimites lê config/limites.json. Se o arquivo não existir, retorna nil e erro nil (opcional).
func CarregarLimites() (*Limites, error) {
	caminho := CaminhoLimites()

	dados, err := os.ReadFile(caminho)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil // Arquivo opcional
		}
		return nil, fmt.Errorf("erro ao ler arquivo de limites %s: %w", caminho, err)
	}

	if len(dados) == 0 {
		return nil, fmt.Errorf("%w: arquivo %s está vazio", ErroLimitesCorrompido, caminho)
	}

	var l Limites
	if err := json.Unmarshal(dados, &l); err != nil {
		return nil, fmt.Errorf("%w: JSON inválido em %s (%v)", ErroLimitesCorrompido, caminho, err)
	}

	return &l, nil
}

// ObterLimiteModelo busca os limites de um modelo (fazendo correspondência insensível a maiúsculas/minúsculas).
func (l *Limites) ObterLimiteModelo(nomeModelo string) (LimiteModelo, bool) {
	if l == nil || len(l.Modelos) == 0 {
		return LimiteModelo{}, false
	}

	// Correspondência exata
	if lim, ok := l.Modelos[nomeModelo]; ok {
		return lim, true
	}

	// Correspondência case-insensitive
	for k, v := range l.Modelos {
		if strings.EqualFold(k, nomeModelo) {
			return v, true
		}
	}

	return LimiteModelo{}, false
}
