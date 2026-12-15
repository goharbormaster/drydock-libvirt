package main

import (
	"time"

	model "github.com/goharbormaster/harbormaster/pkg/plugins"
)

// Fallback defaults for the operator-editable plugin settings below
// (Settings → Drydocks). Values come from PluginConfig.Settings at
// Init; these constants apply when a setting is unset or invalid.
const (
	defaultURI              = "qemu:///system"
	defaultVirshPath        = "virsh"
	defaultStoragePool      = "default"
	defaultNetwork          = "default"
	defaultOperationTimeout = 5 * time.Minute
	defaultIPLookupTimeout  = 2 * time.Minute
	defaultIPPollInterval   = 3 * time.Second
	// stopGracePeriod bounds the graceful-shutdown wait in StopVM
	// before falling back to virsh destroy.
	stopGracePeriod = 60 * time.Second
)

var ConnectionSchema = []model.ConnFieldSchema{
	{
		Key:         "uri",
		Hint:        "libvirt connection URI, e.g. qemu:///system \u2014 must be reachable by the virsh binary on this host.",
		Label:       "Libvirt URI",
		Labels:      map[string]string{"en": "Libvirt URI"},
		Type:        "text",
		Placeholder: defaultURI + " or qemu+ssh://user@host/system",
		Default:     defaultURI,
		Required:    true,
	},
	{
		Key:         "virshPath",
		Hint:        "Path to the virsh binary (empty = look it up on PATH).",
		Label:       "virsh binary path",
		Labels:      map[string]string{"en": "virsh binary path"},
		Type:        "text",
		Placeholder: defaultVirshPath + " (on PATH by default)",
		Default:     defaultVirshPath,
	},
}

// SettingsSchema declares plugin settings editable in
// Settings → Drydocks (delivered via PluginConfig.Settings at Init).
var SettingsSchema = []model.SettingsFieldSchema{
	{
		Key:          "operationTimeoutSeconds",
		Hint:         "Per-operation API timeout in seconds (create/start/stop/delete and status polling). Raise it on slow networks.",
		Label:        "Operation timeout (seconds)",
		Labels:       map[string]string{"en": "Operation timeout (seconds)"},
		Type:         "number",
		Placeholder:  "300",
		Default:      "300",
		Description:  "Per-operation virsh timeout (clone/define/start/stop/delete).",
		Descriptions: map[string]string{"en": "Per-operation virsh timeout (clone/define/start/stop/delete)."},
	},
	{
		Key:          "ipLookupTimeoutSeconds",
		Hint:         "How long to wait for the VM IP address to appear after boot, in seconds.",
		Label:        "IP lookup timeout (seconds)",
		Labels:       map[string]string{"en": "IP lookup timeout (seconds)"},
		Type:         "number",
		Placeholder:  "120",
		Default:      "120",
		Description:  "Overall budget for GetVMIP while waiting for the guest IP (qemu-guest-agent or DHCP lease).",
		Descriptions: map[string]string{"en": "Overall budget for GetVMIP while waiting for the guest IP (qemu-guest-agent or DHCP lease)."},
	},
	{
		Key:          "ipPollIntervalSeconds",
		Hint:         "Delay between IP address polls while waiting for the VM to report an address, in seconds.",
		Label:        "IP poll interval (seconds)",
		Labels:       map[string]string{"en": "IP poll interval (seconds)"},
		Type:         "number",
		Placeholder:  "3",
		Default:      "3",
		Description:  "Delay between domifaddr polls during IP lookup.",
		Descriptions: map[string]string{"en": "Delay between domifaddr polls during IP lookup."},
	},
}

// AdditionalSchema declares deployment-wide additional fields.
var AdditionalSchema = []model.AdditionalFieldSchema{
	{
		ConnFieldSchema: model.ConnFieldSchema{
			Key:         "image",
			Hint:        "Base cloud image to clone for nodes (name or path in the storage pool, e.g. ubuntu.qcow2).",
			Label:       "Fallback image (base volume)",
			Labels:      map[string]string{"en": "Fallback image (base volume)"},
			Type:        "text",
			Placeholder: "Base volume name in the storage pool when the deploy form sets no template",
		},
	},
	{
		ConnFieldSchema: model.ConnFieldSchema{
			Key:         "storagePool",
			Hint:        "libvirt storage pool holding images and node disks (e.g. default).",
			Label:       "Storage pool",
			Labels:      map[string]string{"en": "Storage pool"},
			Type:        "text",
			Placeholder: defaultStoragePool + " (libvirt storage pool)",
			Default:     defaultStoragePool,
		},
	},
	{
		ConnFieldSchema: model.ConnFieldSchema{
			Key:         "network",
			Hint:        "libvirt network name to attach domain NICs to.",
			Label:       "Network",
			Labels:      map[string]string{"en": "Network"},
			Type:        "text",
			Placeholder: defaultNetwork + " (libvirt network name)",
			Default:     defaultNetwork,
		},
	},
	{
		ConnFieldSchema: model.ConnFieldSchema{
			Key:         "maxConcurrentVMOperations",
			Hint:        "How many VM operations this drydock may run in parallel (1 = sequential, safest on small hosts).",
			Label:       "Max concurrent VM operations",
			Labels:      map[string]string{"en": "Max concurrent VM operations"},
			Type:        "number",
			Placeholder: "1",
			Default:     "1",
		},
	},
}

// PerNodeSchema declares per-network/per-disk fields.
var PerNodeSchema = []model.PerNodeFieldSchema{
	{
		ConnFieldSchema: model.ConnFieldSchema{
			Key:         "network",
			Hint:        "libvirt network name to attach domain NICs to.",
			Label:       "Network",
			Labels:      map[string]string{"en": "Network"},
			Type:        "text",
			Placeholder: "Libvirt network for this node (overrides deployment network)",
		},
		Target: model.PerNodeTargetNetwork,
	},
	{
		ConnFieldSchema: model.ConnFieldSchema{
			Key:         "volume",
			Hint:        "Storage volume for this data disk (an existing volume in the pool, or a name to create).",
			Label:       "Volume name",
			Labels:      map[string]string{"en": "Volume name"},
			Type:        "text",
			Placeholder: "Volume name for this data disk (optional)",
		},
		Target: model.PerNodeTargetDisk,
	},
}
