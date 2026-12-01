// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	// SchemeGroupVersion is group version used to register these objects.
	// This name is used by applyconfiguration generators (e.g. controller-gen).
	SchemeGroupVersion = schema.GroupVersion{Group: "overlay.networking.metal.ironcore.dev", Version: "v1alpha1"}

	// GroupVersion is an alias for SchemeGroupVersion, for backward compatibility.
	GroupVersion = SchemeGroupVersion

	// SchemeBuilder is used to add go types to the GroupVersionKind scheme.
	SchemeBuilder = runtime.NewSchemeBuilder(func(scheme *runtime.Scheme) error {
		metav1.AddToGroupVersion(scheme, SchemeGroupVersion)
		return nil
	})

	// AddToScheme adds the types in this group-version to the given scheme.
	AddToScheme = SchemeBuilder.AddToScheme
)

const (
	// FinalizerName is the identifier used by overlay controllers to perform cleanup before a resource is deleted.
	FinalizerName = "overlay.networking.metal.ironcore.dev/finalizer"

	// DangerouslySetVNILabel pins a resource's VNI to the label value verbatim instead of
	// allocating one from the fabric's VNI pool. It applies to RoutingDomains and
	// NetworkAttachments, which share a single VNI namespace.
	//
	// Dangerous because it bypasses pool allocation: the operator cannot guarantee the chosen
	// VNI is free, so a bad value risks a collision. The validating webhook enforces guardrails:
	// the value must be an integer in 1..16777214, must be unique across RoutingDomains,
	// NetworkAttachments, and EVPNInstances in the namespace, and must fall outside every fabric
	// VNI pool range (those are reserved for auto-allocation).
	//
	// The pinned VNI is immutable: once set it cannot be changed or removed, and the label cannot
	// be added to an existing resource — recreate the resource to pin or unpin a VNI. When the
	// label is absent, the VNI is allocated from the pool as usual.
	DangerouslySetVNILabel = "networking.metal.ironcore.dev/dangerously-set-vni"
)
