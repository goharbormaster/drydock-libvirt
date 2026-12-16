# libvirt/KVM Drydock

<a href="#contributors"><img src="https://img.shields.io/badge/all_contributors-0-orange.svg?style=flat-square" alt="All Contributors"></a>

Provisions Kubernetes nodes as **KVM guests** via the `virsh` CLI (libvirt) — no cgo/libvirt bindings, so the binary stays `CGO_ENABLED=0` pure Go like every other drydock. Works against a local hypervisor (`qemu:///system`) or a remote host over SSH (`qemu+ssh://user@host/system`); authentication is virsh/ssh's (agent, key files) — HarborMaster stores no hypervisor credentials of its own.

The deploy form's **template** is the name of a base volume in the configured storage pool (a prepared qcow2 with systemd + SSH + containerd, e.g. built once with `virt-clone`/golden-image tooling). Each node gets a cloned volume `<node>.qcow2`; further disks are fresh volumes in the same pool attached as virtio disks.

## Installation via HarborMaster CLI

Install this drydock into HarborMaster from its GitHub release
(SHA-256-verified) with one command:

```bash
harbormaster drydock install goharbormaster/drydock-libvirt
# or by bare name via the plugin index (latest release):
harbormaster drydock install libvirt
```

Requires the `drydocks:manage` permission on the HarborMaster server.
Afterwards the plugin appears in the Drydocks view with its connection
settings. Building from source is covered below.

## Prerequisites

1. `virsh` on the HarborMaster host (or wherever this plugin binary runs), with access to the target hypervisor.
2. A prepared base volume in the storage pool: systemd as PID 1, SSH for the provision user, containerd/kubelet prerequisites.
3. The bridge/libvirt network the nodes should land on (`default` NAT works for single-node demos; a bridged network is needed for node-to-node/VIP traffic).

## Connection fields

| Field | Required | Description |
|---|---|---|
| `uri` | yes (defaulted) | Libvirt URI: `qemu:///system` (default), `qemu+ssh://user@host/system`, `qemu:///session`, … |
| `virshPath` | no | virsh binary path (default `virsh` from PATH) |

## Additional fields

| Field | Default | Description |
|---|---|---|
| `image` | — | Fallback base volume name when the deploy form sets no template |
| `storagePool` | `default` | Libvirt storage pool holding base + per-node volumes |
| `network` | `default` | Libvirt network for node interfaces |
| `maxConcurrentVMOperations` | `1` | Host-level cap on parallel VM operations |

Per-node fields: `network` (per-node network override) and `volume` (explicit volume name for a data disk).

## Plugin settings (Settings → Drydocks)

`operationTimeoutSeconds` (300), `ipLookupTimeoutSeconds` (120), `ipPollIntervalSeconds` (3).

## Behavior & limitations

- **CreateVM** clones the base volume (`virsh vol-clone`), creates extra data-disk volumes (`vol-create-as`), defines the domain (memory from the request, vcpus, virtio disks/interfaces, VNC + serial console) and starts it. Re-running without `force` resumes (starts) the existing domain, tolerating virsh's "already active" response; `force` destroys, undefines, deletes volumes and recreates.
- **GetVMIP** polls `virsh domifaddr --source agent` (needs qemu-guest-agent in the guest), falling back to `--source lease` (DHCP lease table).
- **StopVM** issues `virsh shutdown` and polls `domstate`; after the grace period it falls back to `virsh destroy`.
- **DeleteVM** destroys + undefines the domain and deletes its root/data volumes from the pool.
- **Disks:** disk 0 is the cloned base volume (its size request is ignored — the clone inherits the base image size; grow it in the guest); further disks are pool volumes (`<node>-data-<i>.qcow2` unless overridden), deleted with the node.
- **Networking:** nodes land on the configured libvirt network. With the default NAT network, node-to-node traffic, the control-plane VIP (kube-vip), and port exposure happen on libvirt's internal NAT — use a routed/bridged network for multi-node clusters you intend to reach from outside.
- The template is a **volume name**, not a host path: wrap raw host images into the pool first (`virsh vol-upload`).

## Build & install

Built by `cmd/tools/buildplugins` into `plugins/drydocks/<os>/<arch>/libvirt.hdp` (+ this README as `libvirt.md`) like every plugin, or upload the binary in the Drydocks view / `harbormaster drydock install`. The `virsh` binary must be reachable from the plugin process (PATH or `virshPath`).


## Contributors

<!-- ALL-CONTRIBUTORS-LIST:START - Do not remove or modify this section -->
<!-- prettier-ignore-start -->
<!-- markdownlint-disable -->
<!-- markdownlint-restore -->
<!-- prettier-ignore-end -->

<!-- ALL-CONTRIBUTORS-LIST:END -->

This project follows the [all-contributors](https://github.com/all-contributors/all-contributors) specification. Contributions of any kind welcome!
