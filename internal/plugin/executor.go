package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/delivery-station/ds/pkg/log"

	pkgplugin "github.com/delivery-station/ds/pkg/plugin"
	"github.com/delivery-station/ds/pkg/types"
	"github.com/hashicorp/go-plugin"
)

// Executor handles plugin execution
type Executor struct {
	manager *Manager
	config  *types.Config
	timeout time.Duration
}

// NewExecutor creates a new plugin executor
func NewExecutor(manager *Manager, cfg *types.Config) *Executor {
	timeout := types.DefaultPluginTimeout
	if cfg != nil && cfg.Plugins.Timeout != nil {
		timeout = *cfg.Plugins.Timeout
	}
	return &Executor{
		manager: manager,
		config:  cfg,
		timeout: timeout,
	}
}

// pluginStartTimeout bounds starting a plugin and its handshake, also when
// plugins.timeout is 0; a shorter plugins.timeout applies instead.
const pluginStartTimeout = time.Minute

// SetTimeout sets the limit for one plugin run, startup included.
// 0 means no timeout; a negative value makes every run time out at once.
func (e *Executor) SetTimeout(timeout time.Duration) {
	e.timeout = timeout
}

func (e *Executor) timeoutError() error {
	return fmt.Errorf("plugin execution timed out after %s (raise plugins.timeout or DS_PLUGINS_TIMEOUT; 0 disables the timeout)", e.timeout)
}

// ExecutePlugin executes a plugin with the given arguments
func (e *Executor) ExecutePlugin(pluginName, operation string, args []string) (int, error) {
	// Get plugin info
	p, err := e.manager.GetPlugin(pluginName)
	if err != nil {
		return 1, fmt.Errorf("plugin '%s' not found. Use 'ds plugin list' to see available plugins", pluginName)
	}

	// Validate plugin
	if err := e.manager.ValidatePlugin(pluginName); err != nil {
		return 1, fmt.Errorf("plugin '%s' is invalid: %w", pluginName, err)
	}

	log.Debug("Executing plugin", "name", pluginName, "operation", operation, "args", args)

	if strings.TrimSpace(operation) == "" {
		return 1, fmt.Errorf("no operation specified")
	}

	result, exitCode, err := e.runPlugin(pluginName, p, operation, args)
	if err != nil {
		return exitCode, err
	}

	if result.Stdout != "" {
		fmt.Println(result.Stdout)
	}
	if result.Stderr != "" {
		fmt.Fprint(os.Stderr, result.Stderr)
	}

	if result.Error != "" {
		return result.ExitCode, fmt.Errorf("%s", result.Error)
	}

	if exitCode == 0 {
		finalizers := e.collectFinalizers(pluginName, result)
		e.invokeFinalizers(finalizers)
	}

	return exitCode, nil
}

func (e *Executor) runPlugin(pluginName string, info *types.PluginInfo, operation string, args []string) (*types.ExecutionResult, int, error) {
	if strings.TrimSpace(operation) == "" {
		return nil, 1, fmt.Errorf("no operation specified")
	}

	// The timeout covers the whole run: starting the plugin, the handshake and Execute.
	// 0 means no timeout; a negative value has already expired.
	if e.timeout < 0 {
		return nil, 124, e.timeoutError()
	}
	ctx, cancel := context.Background(), context.CancelFunc(func() {})
	startTimeout := pluginStartTimeout
	if e.timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, e.timeout)
		startTimeout = min(startTimeout, e.timeout)
	}
	defer cancel()

	client := plugin.NewClient(&plugin.ClientConfig{
		HandshakeConfig: pkgplugin.Handshake,
		Plugins:         pkgplugin.PluginMap,
		Cmd:             exec.Command(info.Path),
		AllowedProtocols: []plugin.Protocol{
			plugin.ProtocolGRPC,
		},
		Logger:       log.Named("plugin-executor"),
		StartTimeout: startTimeout,
	})
	defer client.Kill()

	rpcClient, err := client.Client()
	if err != nil {
		// ctx was created first with the same limit, so it has expired when startup timed out
		if ctx.Err() != nil {
			return nil, 124, e.timeoutError()
		}
		return nil, 1, fmt.Errorf("failed to connect to plugin: %w", err)
	}

	raw, err := rpcClient.Dispense("ds-plugin")
	if err != nil {
		return nil, 1, fmt.Errorf("failed to dispense plugin: %w", err)
	}

	dsPlugin, ok := raw.(types.PluginProtocol)
	if !ok {
		return nil, 1, fmt.Errorf("plugin does not implement PluginProtocol")
	}

	if e.config != nil {
		// Create a filtered copy of the config for the plugin
		// We only want to provide settings relevant to THIS plugin
		filteredConfig := *e.config // Shallow copy
		filteredConfig.Settings = make(map[string]map[string]interface{})

		if pluginConfig, ok := e.config.Settings[pluginName]; ok {
			filteredConfig.Settings[pluginName] = pluginConfig
		}

		// Also include "generic" settings if they exist
		if genericConfig, ok := e.config.Settings["generic"]; ok {
			filteredConfig.Settings["generic"] = genericConfig
		}

		ctx = types.WithHostConfigPayload(ctx, &filteredConfig)
	}

	result, err := dsPlugin.Execute(ctx, operation, args)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, 124, e.timeoutError()
		}
		return nil, 1, fmt.Errorf("plugin execution failed: %w", err)
	}

	return result, result.ExitCode, nil
}

func (e *Executor) executeFinalizer(req types.FinalizerRequest) (int, error) {
	finalizerName := strings.TrimSpace(req.Name)
	if finalizerName == "" {
		return 1, fmt.Errorf("finalizer name cannot be empty")
	}

	operation := strings.TrimSpace(req.Operation)
	if operation == "" {
		operation = "upload"
	}

	log.Info("Executing finalizer plugin", "plugin", finalizerName, "operation", operation)

	finalizerInfo, err := e.manager.GetPlugin(finalizerName)
	if err != nil {
		return 1, fmt.Errorf("finalizer plugin '%s' not found: %w", finalizerName, err)
	}

	if err := e.manager.ValidatePlugin(finalizerName); err != nil {
		return 1, fmt.Errorf("finalizer plugin '%s' is invalid: %w", finalizerName, err)
	}

	normalizedArgs := normalizeFinalizerArgs(req.Args)
	result, exitCode, err := e.runPlugin(finalizerName, finalizerInfo, operation, normalizedArgs)
	if err != nil {
		return exitCode, fmt.Errorf("finalizer plugin '%s' failed: %w", finalizerName, err)
	}

	if result.Stdout != "" {
		fmt.Println(result.Stdout)
	}
	if result.Stderr != "" {
		fmt.Fprint(os.Stderr, result.Stderr)
	}
	if result.Error != "" {
		return result.ExitCode, fmt.Errorf("finalizer plugin '%s' reported error: %s", finalizerName, result.Error)
	}
	if result.ExitCode != 0 {
		return result.ExitCode, fmt.Errorf("finalizer plugin '%s' exited with status %d", finalizerName, result.ExitCode)
	}

	log.Info("Finalizer plugin completed", "plugin", finalizerName, "operation", operation)
	return 0, nil
}

func (e *Executor) invokeFinalizers(finalizers []types.FinalizerRequest) {
	for _, finalizer := range finalizers {
		exitCode, err := e.executeFinalizer(finalizer)
		if err != nil {
			log.Warn("Finalizer execution failed", "plugin", finalizer.Name, "operation", finalizer.Operation, "exit_code", exitCode, "error", err)
		}
	}
}

func normalizeFinalizerArgs(args []string) []string {
	if len(args) == 0 {
		return nil
	}

	normalized := make([]string, 0, len(args))
	positional := 0

	for _, raw := range args {
		token := strings.TrimSpace(raw)
		if token == "" {
			continue
		}

		if strings.Contains(token, "=") && !strings.HasPrefix(token, "=") {
			normalized = append(normalized, token)
			continue
		}

		normalized = append(normalized, fmt.Sprintf("arg%d=%s", positional, token))
		positional++
	}

	if len(normalized) == 0 {
		return nil
	}

	return normalized
}

func (e *Executor) collectFinalizers(pluginName string, result *types.ExecutionResult) []types.FinalizerRequest {
	type key struct {
		name      string
		operation string
		args      string
	}

	seen := make(map[key]struct{})
	appendFinalizer := func(f types.FinalizerRequest, output *[]types.FinalizerRequest) {
		name := strings.TrimSpace(f.Name)
		if name == "" {
			return
		}
		if strings.EqualFold(name, strings.TrimSpace(pluginName)) {
			return
		}

		operation := strings.TrimSpace(f.Operation)
		if operation == "" {
			operation = "upload"
		}

		argsCopy := append([]string{}, f.Args...)
		for i := range argsCopy {
			argsCopy[i] = strings.TrimSpace(argsCopy[i])
		}

		dedupKey := key{
			name:      strings.ToLower(name),
			operation: strings.ToLower(operation),
			args:      strings.Join(argsCopy, "\u0000"),
		}
		if _, ok := seen[dedupKey]; ok {
			return
		}
		seen[dedupKey] = struct{}{}

		*output = append(*output, types.FinalizerRequest{
			Name:      name,
			Operation: operation,
			Args:      argsCopy,
		})
	}

	finalizers := make([]types.FinalizerRequest, 0)

	if result != nil {
		for _, f := range result.Finalizers {
			appendFinalizer(f, &finalizers)
		}
	}

	return finalizers
}
