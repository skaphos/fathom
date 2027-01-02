/*
SPDX-FileCopyrightText: 2026 Rillan AI LLC
SPDX-License-Identifier: MIT
*/

// Package capability lists the parts of Fathom that can be turned on and off on
// their own, each with the permissions only it needs (specs/016-capability-selection).
// Everything else is the core.
//
// The manager and the RBAC generator both read this list, so it imports nothing
// from internal/app, internal/adapter or internal/controller.
package capability

import "slices"

// The capabilities that are not an adapter.
const (
	DNSCheck             = "dns-check"
	ActiveProbes         = "active-probes"
	NodeCertificateCheck = "node-certificate-check"
	NodeHealthCheck      = "node-health-check"
)

// Label marks every object that exists for one capability. Its value is the ID.
// It is for finding objects, and is the same in every install.
const Label = "fathom.skaphos.io/capability"

// addonPrefix begins the ID of every adapter's capability.
const addonPrefix = "addon-"

// Capability is one part that can be turned on or off.
type Capability struct {
	// ID is the name in roles, labels and configuration. Renaming one is a
	// breaking configuration change.
	ID string
	// Kind is the check kind it runs, if any.
	Kind string
	// Adapter is the built-in adapter it runs, if any.
	Adapter string
	// DefaultOn is its state in an install that does not mention it.
	DefaultOn bool
}

// All returns every capability, in a stable order.
func All() []Capability {
	return slices.Clone(all)
}

var all = []Capability{
	{ID: DNSCheck, Kind: "DNSCheck", DefaultOn: true},
	{ID: ActiveProbes, DefaultOn: true},
	{ID: NodeCertificateCheck, Kind: "NodeCertificateCheck", DefaultOn: true},
	{ID: NodeHealthCheck, Kind: "NodeHealthCheck", DefaultOn: true},
	addon("argocd"),
	addon("azure-workload-identity"),
	addon("cert-manager"),
	addon("cilium"),
	addon("coredns"),
	addon("descheduler"),
	addon("envoy-gateway"),
	addon("external-dns"),
	addon("external-secrets"),
	addon("istio"),
	addon("keda"),
	addon("kube-state-metrics"),
	addon("kured"),
	addon("metrics-server"),
	addon("node-local-dns"),
	addon("prometheus-operator"),
	addon("velero"),
	addon("vpa"),
}

func addon(adapter string) Capability {
	return Capability{ID: addonPrefix + adapter, Adapter: adapter, DefaultOn: true}
}
