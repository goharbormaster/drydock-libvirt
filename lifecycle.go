package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"regexp"
	"strings"
	"time"

	model "github.com/goharbormaster/harbormaster/pkg/plugins"
)

// domainExists reports whether a domain with this name is defined.
// virsh errors for a missing domain mention "failed to get domain";
// anything else is a real error.
func (c *LibvirtClient) domainExists(ctx context.Context, name string) (bool, error) {
	out, err := c.virsh(ctx, "dominfo", name)
	if err == nil {
		return true, nil
	}
	if strings.Contains(out, "failed to get domain") || strings.Contains(err.Error(), "failed to get domain") {
		return false, nil
	}
	return false, err
}

// startDomain starts a domain, tolerating "already active" (the
// desired state is reached — resume/retry paths hit this).
func (c *LibvirtClient) startDomain(ctx context.Context, name string) error {
	if _, err := c.virsh(ctx, "start", name); err != nil {
		if strings.Contains(err.Error(), "already active") {
			return nil
		}
		return err
	}
	return nil
}

func (c *LibvirtClient) CreateVM(cfg model.CreateVMArgs) error {
	ctx, cancel := context.WithTimeout(context.Background(), c.opTimeout())
	defer cancel()

	existing, err := c.domainExists(ctx, cfg.Name)
	if err != nil {
		return fmt.Errorf("looking up domain %q: %w", cfg.Name, err)
	}
	if existing {
		if !cfg.Force {
			slog.Info("domain already exists and force=false, resuming it", "cluster", cfg.ClusterName, "name", cfg.Name)
			return c.startDomain(ctx, cfg.Name)
		}
		if err := c.deleteDomainAndVolumes(ctx, cfg.Name); err != nil {
			return fmt.Errorf("deleting existing domain %q for recreate: %w", cfg.Name, err)
		}
	}

	image := strings.TrimSpace(cfg.Template)
	if image == "" {
		image = strings.TrimSpace(c.additional["image"])
	}
	if image == "" {
		return fmt.Errorf("no image given: set the deploy template or the image additional field (base volume name in the storage pool)")
	}
	network := strings.TrimSpace(c.additional["network"])
	if len(cfg.Networks) > 0 {
		if v := strings.TrimSpace(cfg.Networks[0].NetworkConfig["network"]); v != "" {
			network = v
		}
	}
	if network == "" {
		network = c.defaultNetworkName()
	}
	pool := c.storagePool()

	rootVol := cfg.Name + ".qcow2"
	// Clear any stale volume from an interrupted earlier attempt so
	// vol-clone does not fail with "already exists".
	_, _ = c.virsh(ctx, "vol-delete", rootVol, "--pool", pool)
	if _, err := c.virsh(ctx, "vol-clone", "--pool", pool, image, rootVol); err != nil {
		return fmt.Errorf("cloning base volume %q to %q: %w", image, rootVol, err)
	}

	var dataVols []string
	for i, disk := range cfg.Disks {
		if i == 0 {
			continue // root disk = cloned base volume
		}
		volName := strings.TrimSpace(disk.DiskConfig["volume"])
		if volName == "" {
			volName = fmt.Sprintf("%s-data-%d.qcow2", cfg.Name, i)
		}
		sizeGB := disk.SizeGB
		if sizeGB <= 0 {
			sizeGB = 10
		}
		_, _ = c.virsh(ctx, "vol-delete", volName, "--pool", pool)
		if _, err := c.virsh(ctx, "vol-create-as", pool, volName, fmt.Sprintf("%dG", sizeGB), "--format", "qcow2"); err != nil {
			return fmt.Errorf("creating data volume %q: %w", volName, err)
		}
		dataVols = append(dataVols, volName)
	}

	xmlDef := buildDomainXML(cfg, pool, rootVol, dataVols, network)
	tmpFile, err := os.CreateTemp("", "harbormaster-libvirt-*.xml")
	if err != nil {
		return fmt.Errorf("create domain xml temp file: %w", err)
	}
	defer os.Remove(tmpFile.Name())
	if _, err := tmpFile.WriteString(xmlDef); err != nil {
		tmpFile.Close()
		return fmt.Errorf("write domain xml: %w", err)
	}
	tmpFile.Close()

	slog.Info("creating domain", "cluster", cfg.ClusterName, "name", cfg.Name, "image", image, "pool", pool, "network", network)
	if _, err := c.virsh(ctx, "define", tmpFile.Name()); err != nil {
		return fmt.Errorf("define domain %q: %w", cfg.Name, err)
	}
	return c.startDomain(ctx, cfg.Name)
}

// buildDomainXML renders the libvirt domain definition. All interpolated
// values are XML-escaped (attribute or text context as appropriate).
func buildDomainXML(cfg model.CreateVMArgs, pool, rootVol string, dataVols []string, network string) string {
	memKiB := cfg.RAM * 1024
	if memKiB <= 0 {
		memKiB = 2048 * 1024
	}
	vcpus := cfg.CPU
	if vcpus <= 0 {
		vcpus = 1
	}
	var b strings.Builder
	b.WriteString("<domain type=\"kvm\">\n")
	fmt.Fprintf(&b, "  <name>%s</name>\n", escText(cfg.Name))
	fmt.Fprintf(&b, "  <memory unit=\"KiB\">%d</memory>\n", memKiB)
	fmt.Fprintf(&b, "  <vcpu>%d</vcpu>\n", vcpus)
	b.WriteString("  <os><type arch=\"x86_64\">hvm</type></os>\n")
	b.WriteString("  <devices>\n")
	vols := append([]string{rootVol}, dataVols...)
	for i, vol := range vols {
		dev := fmt.Sprintf("vd%c", 'a'+i)
		b.WriteString("    <disk type=\"volume\" device=\"disk\">\n")
		b.WriteString("      <driver name=\"qemu\" type=\"qcow2\"/>\n")
		fmt.Fprintf(&b, "      <source pool=\"%s\" volume=\"%s\"/>\n", escAttr(pool), escAttr(vol))
		fmt.Fprintf(&b, "      <target dev=\"%s\" bus=\"virtio\"/>\n", dev)
		b.WriteString("    </disk>\n")
	}
	b.WriteString("    <interface type=\"network\">\n")
	fmt.Fprintf(&b, "      <source network=\"%s\"/>\n", escAttr(network))
	b.WriteString("      <model type=\"virtio\"/>\n")
	b.WriteString("    </interface>\n")
	b.WriteString("    <graphics type=\"vnc\" autoport=\"yes\"/>\n")
	b.WriteString("    <serial type=\"pty\"><target port=\"0\"/></serial>\n")
	b.WriteString("    <console type=\"pty\"><target port=\"0\"/></console>\n")
	b.WriteString("  </devices>\n")
	b.WriteString("</domain>\n")
	return b.String()
}

func escText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func escAttr(s string) string {
	return strings.NewReplacer(
		"&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&apos;",
	).Replace(s)
}

// deleteDomainAndVolumes destroys/undefines the domain (if present)
// and deletes its root + data volumes from the configured pool.
func (c *LibvirtClient) deleteDomainAndVolumes(ctx context.Context, name string) error {
	// destroy/undefine errors are tolerated: the domain may already
	// be stopped or gone (delete is idempotent across retries).
	_, _ = c.virsh(ctx, "destroy", name)
	_, _ = c.virsh(ctx, "undefine", name)

	pool := c.storagePool()
	out, err := c.virsh(ctx, "vol-list", "--pool", pool)
	if err != nil {
		return fmt.Errorf("listing volumes in pool %q: %w", pool, err)
	}
	rootVol := name + ".qcow2"
	dataPrefix := name + "-data-"
	for _, line := range strings.Split(out, "\n") {
		vol := strings.TrimSpace(line)
		if vol == "" || vol == "Name" || strings.HasPrefix(vol, "----") {
			continue
		}
		if vol == rootVol || strings.HasPrefix(vol, dataPrefix) {
			if _, err := c.virsh(ctx, "vol-delete", vol, "--pool", pool); err != nil {
				slog.Warn("deleting volume failed", "volume", vol, "error", err)
			}
		}
	}
	return nil
}

func (c *LibvirtClient) DeleteVM(cfg model.DeleteVMArgs) error {
	ctx, cancel := context.WithTimeout(context.Background(), c.opTimeout())
	defer cancel()
	if err := c.deleteDomainAndVolumes(ctx, cfg.Name); err != nil {
		return err
	}
	slog.Info("deleted domain", "cluster", cfg.ClusterName, "name", cfg.Name)
	return nil
}

var ipv4Re = regexp.MustCompile(`\b(\d{1,3}(?:\.\d{1,3}){3})/\d{1,2}\b|\b(\d{1,3}(?:\.\d{1,3}){3})\b`)

func parseFirstIPv4(text string) string {
	for _, m := range ipv4Re.FindAllStringSubmatch(text, -1) {
		ip := m[1]
		if ip == "" {
			ip = m[2]
		}
		if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() != nil {
			return ip
		}
	}
	return ""
}

func (c *LibvirtClient) GetVMIP(cfg model.VMArgs) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.ipTimeout())
	defer cancel()
	for {
		// Prefer the guest agent (authoritative, works on routed
		// networks); fall back to the DHCP lease table.
		for _, source := range []string{"agent", "lease"} {
			out, err := c.virsh(ctx, "domifaddr", cfg.Name, "--source", source)
			if err == nil {
				if ip := parseFirstIPv4(out); ip != "" {
					return ip, nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("timed out waiting for an IP for domain %q", cfg.Name)
		case <-time.After(c.pollInterval()):
		}
	}
}

// domainState returns the raw `virsh domstate` first line (lowercased).
func (c *LibvirtClient) domainState(ctx context.Context, name string) (string, error) {
	out, err := c.virsh(ctx, "domstate", name)
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(strings.Split(out, "\n")[0])
	return strings.ToLower(line), nil
}

func (c *LibvirtClient) StartVM(cfg model.VMArgs) error {
	ctx, cancel := context.WithTimeout(context.Background(), c.opTimeout())
	defer cancel()
	return c.startDomain(ctx, cfg.Name)
}

func (c *LibvirtClient) StopVM(cfg model.VMArgs) error {
	ctx, cancel := context.WithTimeout(context.Background(), c.opTimeout())
	defer cancel()
	if _, err := c.virsh(ctx, "shutdown", cfg.Name); err != nil {
		if !strings.Contains(err.Error(), "not running") {
			// Still try the destroy fallback below via state poll;
			// log and continue to the poll.
			slog.Warn("virsh shutdown failed, polling state before destroy", "name", cfg.Name, "error", err)
		} else {
			return nil // already stopped
		}
	}
	deadline := time.Now().Add(stopGracePeriod)
	for time.Now().Before(deadline) {
		state, err := c.domainState(ctx, cfg.Name)
		if err == nil && state != "running" {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	// Graceful shutdown did not take: force power-off.
	_, err := c.virsh(ctx, "destroy", cfg.Name)
	return err
}

func (c *LibvirtClient) GetVMPowerState(cfg model.VMArgs) (model.PowerState, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.opTimeout())
	defer cancel()
	state, err := c.domainState(ctx, cfg.Name)
	if err != nil {
		return model.PowerStateUnknown, err
	}
	if state == "running" {
		return model.PowerStateOn, nil
	}
	return model.PowerStateOff, nil
}
