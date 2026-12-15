package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strconv"
	"strings"
	"time"

	model "github.com/goharbormaster/harbormaster/pkg/plugins"
)

// LibvirtClient is a libvirt/KVM drydock driving the `virsh` CLI as a
// subprocess (no cgo/libvirt bindings, keeping CGO_ENABLED=0 builds).
// Remote hypervisors are reached through the libvirt URI
// (e.g. qemu+ssh://user@host/system); authentication is virsh's.
// Nodes are KVM guests cloned from a base volume in a storage pool.
type LibvirtClient struct {
	uri              string
	virshPath        string
	additional       map[string]string
	operationTimeout time.Duration
	ipLookupTimeout  time.Duration
	ipPollInterval   time.Duration
	run              commandRunner
}

// commandRunner executes a command and returns its combined output.
// Injectable for tests (fake virsh); production uses execRunner.
type commandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

func execRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.Bytes(), err
}

func (c *LibvirtClient) Init(config model.PluginConfig) error {
	c.uri = strings.TrimSpace(config.Conn["uri"])
	if c.uri == "" {
		c.uri = defaultURI
	}
	c.virshPath = strings.TrimSpace(config.Conn["virshPath"])
	if c.virshPath == "" {
		c.virshPath = defaultVirshPath
	}
	c.additional = config.Additional
	c.operationTimeout = secondsSetting(config.Settings, "operationTimeoutSeconds", defaultOperationTimeout)
	c.ipLookupTimeout = secondsSetting(config.Settings, "ipLookupTimeoutSeconds", defaultIPLookupTimeout)
	c.ipPollInterval = secondsSetting(config.Settings, "ipPollIntervalSeconds", defaultIPPollInterval)
	if c.run == nil {
		c.run = execRunner
	}
	return nil
}

// secondsSetting parses an integer-seconds plugin setting, falling
// back (with a warning) when unset, non-numeric, or non-positive.
func secondsSetting(settings map[string]string, key string, fallback time.Duration) time.Duration {
	raw, ok := settings[key]
	if !ok || strings.TrimSpace(raw) == "" {
		return fallback
	}
	secs, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || secs <= 0 {
		slog.Warn("ignoring invalid plugin setting value, using default",
			"key", key, "value", raw, "default", fallback.String())
		return fallback
	}
	return time.Duration(secs) * time.Second
}

func (c *LibvirtClient) opTimeout() time.Duration {
	if c.operationTimeout > 0 {
		return c.operationTimeout
	}
	return defaultOperationTimeout
}

func (c *LibvirtClient) ipTimeout() time.Duration {
	if c.ipLookupTimeout > 0 {
		return c.ipLookupTimeout
	}
	return defaultIPLookupTimeout
}

func (c *LibvirtClient) pollInterval() time.Duration {
	if c.ipPollInterval > 0 {
		return c.ipPollInterval
	}
	return defaultIPPollInterval
}

// virsh runs one virsh subcommand against the configured URI and
// returns its combined output. Errors carry the virsh output tail.
func (c *LibvirtClient) virsh(ctx context.Context, args ...string) (string, error) {
	full := append([]string{"-c", c.uri}, args...)
	out, err := c.run(ctx, c.virshPath, full...)
	text := strings.TrimSpace(string(out))
	if err != nil {
		return text, fmt.Errorf("virsh %s: %w: %s", strings.Join(args, " "), err, tailLine(text))
	}
	return text, nil
}

func tailLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return strings.TrimSpace(s[i+1:])
	}
	return s
}

// storagePool resolves the configured pool (default "default").
func (c *LibvirtClient) storagePool() string {
	if v := strings.TrimSpace(c.additional["storagePool"]); v != "" {
		return v
	}
	return defaultStoragePool
}

// defaultNetworkName resolves the deployment network (default "default").
func (c *LibvirtClient) defaultNetworkName() string {
	if v := strings.TrimSpace(c.additional["network"]); v != "" {
		return v
	}
	return defaultNetwork
}
