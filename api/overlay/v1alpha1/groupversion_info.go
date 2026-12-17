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
	SchemeGroupVersion = schema.GroupVersion{Group: "overlay.wireapi.dev", Version: "v1alpha1"}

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
	FinalizerName = "overlay.wireapi.dev/finalizer"

	// EncapsulationIDLabel records spec.encapsulation.id for efficient lookup
	// of NetworkAttachments sharing an encapsulation value. It is set by the
	// overlay controller and is not consumed by controller logic.
	EncapsulationIDLabel = "overlay.wireapi.dev/encapsulation-id"

	// ExternalPeeringLabel is applied to all sub-resources created by an ExternalPeering controller,
	// linking them back to the owning ExternalPeering resource.
	ExternalPeeringLabel = "overlay.wireapi.dev/external-peering"

	// ExternalPeeringSharedLabelValue is the value used for all sub-resources created by an ExternalPeering controller,
	// indicating that they are (potentially) shared between multiple ExternalPeering resources.
	ExternalPeeringSharedLabelValue = "shared"
)
