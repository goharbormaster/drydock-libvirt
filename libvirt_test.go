package main

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	model "github.com/goharbormaster/harbormaster/pkg/plugins"
)

// fakeVirsh is a minimal stateful virsh stand-in: domains, volumes and
// recorded calls, mirroring real virsh error shapes.
type fakeVirsh struct {
	mu        sync.Mutex
	domains   map[string]bool // name -> running
	volumes   map[string]bool
	calls     []string
	defineXML string
	ip        string
}

func newFakeVirsh() *fakeVirsh {
	return &fakeVirsh{
		domains: map[string]bool{},
		volumes: map[string]bool{"ubuntu2404.qcow2": true},
		ip:      "192.168.122.42",
	}
}

var errFake = func(format string, args ...any) error { return fmt.Errorf(format, args...) }

func (f *fakeVirsh) run(_ context.Context, _ string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// Strip the leading "-c <uri>" prefix the client adds.
	if len(args) >= 2 && args[0] == "-c" {
		args = args[2:]
	}
	f.calls = append(f.calls, strings.Join(args, " "))
	if len(args) == 0 {
		return nil, errFake("no subcommand")
	}
	sub, rest := args[0], args[1:]
	poolOf := func(a []string) string {
		for i, v := range a {
			if v == "--pool" && i+1 < len(a) {
				return a[i+1]
			}
		}
		return ""
	}
	_ = poolOf
	switch sub {
	case "dominfo":
		name := rest[0]
		if _, ok := f.domains[name]; !ok {
			return nil, errFake("error: failed to get domain '%s'", name)
		}
		return []byte("Name: " + name + "\n"), nil
	case "vol-clone":
		// vol-clone --pool P <base> <new>
		base, newVol := rest[len(rest)-2], rest[len(rest)-1]
		if !f.volumes[base] {
			return nil, errFake("error: failed to get volume '%s'", base)
		}
		if f.volumes[newVol] {
			return nil, errFake("error: volume '%s' already exists", newVol)
		}
		f.volumes[newVol] = true
		return []byte(""), nil
	case "vol-create-as":
		// vol-create-as <pool> <name> <size> --format qcow2
		f.volumes[rest[1]] = true
		return []byte(""), nil
	case "vol-delete":
		delete(f.volumes, rest[0])
		return []byte(""), nil
	case "vol-list":
		var b strings.Builder
		b.WriteString("Name\n----\n")
		for v := range f.volumes {
			b.WriteString(v + "\n")
		}
		return []byte(b.String()), nil
	case "define":
		data, err := os.ReadFile(rest[0])
		if err != nil {
			return nil, errFake("define: %v", err)
		}
		f.defineXML = string(data)
		m := regexp.MustCompile(`<name>([^<]+)</name>`).FindStringSubmatch(f.defineXML)
		if m == nil {
			return nil, errFake("define: no <name>")
		}
		if _, ok := f.domains[m[1]]; !ok {
			f.domains[m[1]] = false
		}
		return []byte(""), nil
	case "start":
		name := rest[0]
		if _, ok := f.domains[name]; !ok {
			return nil, errFake("error: failed to get domain '%s'", name)
		}
		if f.domains[name] {
			return nil, errFake("error: Requested operation is not valid: domain is already active")
		}
		f.domains[name] = true
		return []byte(""), nil
	case "shutdown":
		name := rest[0]
		if _, ok := f.domains[name]; !ok || !f.domains[name] {
			return nil, errFake("error: Requested operation is not valid: domain is not running")
		}
		f.domains[name] = false
		return []byte(""), nil
	case "destroy":
		if _, ok := f.domains[rest[0]]; ok {
			f.domains[rest[0]] = false
		}
		return []byte(""), nil
	case "undefine":
		delete(f.domains, rest[0])
		return []byte(""), nil
	case "domstate":
		running, ok := f.domains[rest[0]]
		if !ok {
			return nil, errFake("error: failed to get domain '%s'", rest[0])
		}
		if running {
			return []byte("running\n"), nil
		}
		return []byte("shut off\n"), nil
	case "domifaddr":
		name := rest[0]
		if !f.domains[name] {
			return nil, errFake("error: domain '%s' is not running", name)
		}
		return []byte("vnet0 52:54:00:aa:bb:cc ipv4 " + f.ip + "/24\n"), nil
	}
	return nil, errFake("fake virsh: unhandled %s", sub)
}

func newTestClient(t *testing.T, fake *fakeVirsh) *LibvirtClient {
	t.Helper()
	c := &LibvirtClient{}
	if err := c.Init(model.PluginConfig{
		Conn:       map[string]string{"uri": "qemu:///system"},
		Additional: map[string]string{},
	}); err != nil {
		t.Fatal(err)
	}
	c.run = fake.run
	c.ipPollInterval = time.Millisecond
	return c
}

func TestLibvirtCreateIPPowerDelete(t *testing.T) {
	fake := newFakeVirsh()
	c := newTestClient(t, fake)

	create := model.CreateVMArgs{
		VMArgs:   model.VMArgs{ClusterName: "demo", Name: "demo-control-plane-01.k8s.local"},
		CPU:      2,
		RAM:      4096,
		Template: "ubuntu2404.qcow2",
		Disks:    []model.Disk{{SizeGB: 20}, {SizeGB: 10}},
		Networks: []model.Network{{NetworkConfig: map[string]string{"network": "prodnet"}}},
	}
	if err := c.CreateVM(create); err != nil {
		t.Fatal(err)
	}
	// Root volume cloned, data volume created in the default pool.
	if !fake.volumes["demo-control-plane-01.k8s.local.qcow2"] {
		t.Fatalf("root volume not cloned: %v", fake.volumes)
	}
	if !fake.volumes["demo-control-plane-01.k8s.local-data-1.qcow2"] {
		t.Fatalf("data volume not created: %v", fake.volumes)
	}
	// Domain XML: memory in KiB, vcpus, both disks, per-node network.
	for _, want := range []string{
		"<memory unit=\"KiB\">4194304</memory>",
		"<vcpu>2</vcpu>",
		"volume=\"demo-control-plane-01.k8s.local.qcow2\"",
		"volume=\"demo-control-plane-01.k8s.local-data-1.qcow2\"",
		"<source network=\"prodnet\"/>",
		"dev=\"vda\"",
		"dev=\"vdb\"",
	} {
		if !strings.Contains(fake.defineXML, want) {
			t.Errorf("define XML missing %q:\n%s", want, fake.defineXML)
		}
	}
	if st, _ := c.GetVMPowerState(create.VMArgs); st != model.PowerStateOn {
		t.Fatalf("power = %q, want on", st)
	}
	ip, err := c.GetVMIP(create.VMArgs)
	if err != nil || ip != "192.168.122.42" {
		t.Fatalf("GetVMIP = %q, %v", ip, err)
	}

	// Resume path: domain exists, force=false, fake start errors
	// "already active" — must be tolerated.
	if err := c.CreateVM(create); err != nil {
		t.Fatalf("resume CreateVM: %v", err)
	}

	// Stop (graceful) then start again.
	if err := c.StopVM(create.VMArgs); err != nil {
		t.Fatal(err)
	}
	if st, _ := c.GetVMPowerState(create.VMArgs); st != model.PowerStateOff {
		t.Fatalf("after stop power = %q, want off", st)
	}
	// Double stop is a no-op success-path (already stopped).
	if err := c.StopVM(create.VMArgs); err != nil {
		t.Fatalf("second StopVM: %v", err)
	}
	if err := c.StartVM(create.VMArgs); err != nil {
		t.Fatal(err)
	}

	// Force recreate: domain + volumes replaced, ends running.
	force := create
	force.Force = true
	if err := c.CreateVM(force); err != nil {
		t.Fatalf("force recreate: %v", err)
	}
	if st, _ := c.GetVMPowerState(create.VMArgs); st != model.PowerStateOn {
		t.Fatalf("after force power = %q, want on", st)
	}

	if err := c.DeleteVM(model.DeleteVMArgs{VMArgs: create.VMArgs}); err != nil {
		t.Fatal(err)
	}
	if _, ok := fake.domains[create.Name]; ok {
		t.Fatalf("domain still defined after delete: %v", fake.domains)
	}
	for v := range fake.volumes {
		if strings.HasPrefix(v, "demo-control-plane-01") {
			t.Fatalf("volume %q left after delete", v)
		}
	}
}

func TestLibvirtMissingBaseVolumePropagates(t *testing.T) {
	fake := newFakeVirsh()
	c := newTestClient(t, fake)
	err := c.CreateVM(model.CreateVMArgs{
		VMArgs:   model.VMArgs{ClusterName: "demo", Name: "demo-worker-01.k8s.local"},
		CPU:      1,
		RAM:      1024,
		Template: "does-not-exist.qcow2",
	})
	if err == nil || !strings.Contains(err.Error(), "failed to get volume") {
		t.Fatalf("CreateVM err = %v, want vol-clone failure", err)
	}
}

func TestLibvirtNoImageError(t *testing.T) {
	fake := newFakeVirsh()
	c := newTestClient(t, fake)
	err := c.CreateVM(model.CreateVMArgs{
		VMArgs: model.VMArgs{ClusterName: "demo", Name: "demo-worker-01.k8s.local"},
		CPU:    1,
		RAM:    1024,
	})
	if err == nil || !strings.Contains(err.Error(), "no image given") {
		t.Fatalf("CreateVM err = %v, want no-image error", err)
	}
}

func TestLibvirtDomainXMLEscapesValues(t *testing.T) {
	fake := newFakeVirsh()
	c := newTestClient(t, fake)
	// Network name with XML-special chars must be attribute-escaped.
	c.additional["network"] = `bad"net<work>`
	create := model.CreateVMArgs{
		VMArgs:   model.VMArgs{ClusterName: "demo", Name: "demo-worker-02.k8s.local"},
		CPU:      1,
		RAM:      1024,
		Template: "ubuntu2404.qcow2",
	}
	if err := c.CreateVM(create); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fake.defineXML, `bad"net<work>`) {
		t.Fatalf("unescaped network in XML:\n%s", fake.defineXML)
	}
	if !strings.Contains(fake.defineXML, `network="bad&quot;net&lt;work&gt;"`) {
		t.Fatalf("escaped network missing:\n%s", fake.defineXML)
	}
}
