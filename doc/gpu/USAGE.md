## Requirements

- Kubernetes v1.37+, and  optionally [some cluster parameters](../../hack/clusterconfig.yaml) for advanced features, see [Cluster Setup](../CLUSTER_SETUP.md)
- Container runtime needs to support CDI:
  - CRI-O v1.23.0 or newer
  - Containerd v1.7 or newer with CDI enabled
- Optional (recommended): [XPUM Daemon](https://github.com/intel/xpumanager/tree/v2.x/xpumd) (`xpumd`) is required for health monitoring and non-privileged discovery mode. It  can be installed ([Helm chart](https://github.com/intel/xpumanager/blob/v2.x/xpumd/charts/xpumd/README.md)) after Intel GPU DRA driver.

## Deploy resource-driver

### Discovery modes

There are three modes of device details discovery:
- **non-privileged, with xpumd (Recommended)**: the DRA driver publishes the `ResourceSlice` with zero `memory` attribute initially, later when the xpumd is deployed and reports device details (e.g. GPU memory size) - the `ResourceSlice` is updated with populated device attributes.
- **privileged, without xpumd**: the DRA driver queries the device details (e.g. memory size) directly from the GPU kernel driver, and announces them in `ResourceSlice` with all the available attributes populated. The xpumd is not necessary in this case.
- **non-privileged, without xpumd**: the DRA driver has no source of device details (e.g. memory), the devices are announced in `ResourceSlice` as-is, without details - it is still possible to use the devices, but selectors in `ResourceClaim` should take into account missing attributes values.

### Helm Chart

The [Intel GPU Resource Driver Helm Chart](../../charts/intel-gpu-resource-driver) is published
as a package to GitHub OCI registry, and can be installed directly with Helm.

> [!NOTE]
> Starting from v0.10.0, [XPUM Daemon](https://github.com/intel/xpumanager/tree/v2.x/xpumd) is used for GPU health monitoring and device details discovery.
> The Helm chart enables health monitoring by default, but deploys xpumd only with `xpumdEnabled=true`. Otherwise, install xpumd separately.

```console
helm install \
    --namespace "intel-gpu-resource-driver" \
    --create-namespace \
    intel-gpu-resource-driver oci://ghcr.io/intel/intel-gpu-resource-driver-chart
```

See [details](../../charts/intel-gpu-resource-driver/README.md) in the chart directory.

### From sources

```bash
kubectl apply -k 'https://github.com/intel/intel-resource-drivers-for-kubernetes/deployments/gpu?ref=<RELEASE_VERSION>'
```
Example RELEASE_VERSION: `gpu-v0.13.0`.

By default, the kubelet-plugin is deployed on _all_ nodes in the cluster, as no nodeSelector is defined.
To restrict the deployment to GPU-enabled nodes, follow these steps:

1. Install Node Feature Discovery (NFD):

Follow [Node Feature Discovery](https://github.com/kubernetes-sigs/node-feature-discovery) documentation to install and configure NFD in your cluster.

```bash
kubectl apply -k "https://github.com/kubernetes-sigs/node-feature-discovery/deployment/overlays/default?ref=v0.18.3"
```

2. Deploy the DRA driver with new NFD Rules for Intel GPUs:

```bash
kubectl apply -k 'https://github.com/intel/intel-resource-drivers-for-kubernetes/deployments/gpu/overlays/nfd_labeled_nodes?ref=<RELEASE_VERSION>'
```

After NFD is installed and running, the nodes with GPUs will be labeled with:
```bash
intel.feature.node.kubernetes.io/gpu: "true"
```

The GPU DRA driver will be deployed to nodes that have such labels.

When deploying custom resource driver image, change `image:` lines in
[resource-driver](../../deployments/gpu/base/resource-driver.yaml) to match its location.

### deployment/ directory contains all required YAMLs:

* `deployments/gpu/base/device-class.yaml` - pre-defined ResourceClasses that ResourceClaims can refer to.
* `deployments/gpu/base/namespace.yaml` - Kubernetes namespace for GPU Resource Driver.
* `deployments/gpu/base/resource-driver.yaml` - actual resource driver with service account and RBAC policy
  - kubelet-plugin DaemonSet - node-agent, it performs three functions:
    1) supported hardware discovery on Kubernetes cluster node and it's announcement as a ResourceSlice
    2) preparation of the hardware allocated to the ResourceClaims for the Pod that is being started on the node.
    3) unpreparation of the hardware allocated to the ResourceClaims for the Pod that is being started on the node

## Deployment validation

After kubelet-plugin pods are ready, check ResourceSlice objects and their contents:
```bash
$ kubectl get resourceslices
NAME                              NODE    DRIVER          POOL    AGE
00000-gpu.intel.com-arrow-9wfdl   arrow   gpu.intel.com   arrow   3h22m
```

Example contents of the ResourceSlice object:
<details>

```yaml
# kubectl get resourceslice 00000-gpu.intel.com-arrow-hvb9p -o yaml
apiVersion: resource.k8s.io/v1
kind: ResourceSlice
metadata:
  creationTimestamp: "2026-12-17T13:00:19Z"
  generateName: 00000-gpu.intel.com-arrow-
  generation: 25
  name: 00000-gpu.intel.com-arrow-hvb9p
  ownerReferences:
  - apiVersion: v1
    controller: true
    kind: Node
    name: arrow
    uid: 0c92d490-485e-4a2b-9c03-971d9a5bf287
  resourceVersion: "9838179"
  uid: 0abf3f94-b025-4959-9c0a-1a6b6862b8de
spec:
  devices:
  - allowMultipleAllocations: true
    attributes:
      amc:
        bool: false
      driver:
        string: i915
      family:
        string: Intel Graphics
      health:
        string: Healthy
      model:
        string: Arrow Lake-S
      pciAddress:
        string: "0000:00:02.0"
      pciId:
        string: "0x7d67"
      pciRoot:
        string: "00"
      resource.kubernetes.io/pciBusID:
        string: "0000:00:02.0"
      resource.kubernetes.io/pcieRoot:
        string: pci0000:00
      sriov:
        bool: true
      subDeviceId:
        string: "0x7d67"
      subVendorId:
        string: "0x1849"
      type:
        string: gpu
    capacity:
      memory:
        value: "0"
      millicores:
        requestPolicy:
          default: 1k
          validRange:
            min: "250"
        value: 1k
    name: 0000-00-02-0-0x7d67
  - allowMultipleAllocations: true
    attributes:
      amc:
        bool: false
      driver:
        string: xe
      family:
        string: Arc Pro B-Series
      firmware_fantable:
        string: 0.0.0.0
      firmware_gfx:
        string: BMG__21.1182
      firmware_gfx_data:
        string: 'Major : 203, OEM Manufacturing Data : 7, Major VCN : 0'
      firmware_optionrom:
        string: OPROM CODE VERSION:2304240000_OPROM DATA VERSION:2304140000
      firmware_vrconfig:
        string: 0.0.0.0
      health:
        string: Healthy
      model:
        string: B60
      pciAddress:
        string: "0000:04:00.0"
      pciId:
        string: "0xe211"
      pciRoot:
        string: "00"
      resource.kubernetes.io/pciBusID:
        string: "0000:04:00.0"
      resource.kubernetes.io/pcieRoot:
        string: pci0000:00
      sriov:
        bool: true
      subDeviceId:
        string: "0x6023"
      subVendorId:
        string: "0x1849"
      type:
        string: gpu
    capacity:
      memory:
        requestPolicy:
          default: 24480Mi
          validRange:
            min: 6120Mi
        value: 24480Mi
      millicores:
        requestPolicy:
          default: 1k
          validRange:
            min: "250"
        value: 1k
    name: 0000-04-00-0-0xe211
  driver: gpu.intel.com
  nodeName: arrow
  pool:
    generation: 1
    name: arrow
    resourceSliceCount: 1

```

</details>

## Deploying test pod to verify GPU resource-driver works

```bash
$ kubectl apply -f 'https://raw.githubusercontent.com/intel/intel-resource-drivers-for-kubernetes/refs/heads/main/deployments/gpu/examples/pod-inline-gpu.yaml'
resourceclaimtemplate.resource.k8s.io/claim1 created
pod/test-inline-claim created
```

When the Pod gets into Running state, check that GPU was assigned to it:
```bash
$ kubectl logs pod/test-inline-claim
Defaulted container "with-resource" out of: with-resource, without-resource
total 0
drwxr-xr-x    2 root     root            80 Sep 27 09:17 .
drwxr-xr-x    6 root     root           380 Sep 27 09:17 ..
crw-rw-rw-    1 root     root      226,   0 Sep 27 09:17 card0
crw-rw-rw-    1 root     root      226, 128 Sep 27 09:17 renderD128

```

## Notable changes

K8s v1.34 resource.k8s.io/v1 API changed ResourceClaim syntax compared to resource.k8s.io/v1beta1.
In v1, device request must be specified either as `exactly`, or as a priority-ordered list using `firstAvailable`
request type.  Using latter requires `DRAPrioritizedList` [feature gate](../CLUSTER_SETUP.md#useful-and-required-featuregates) to be enabled.

`exactly`-specified request is allocated by the kube-scheduler as-is. The`firstAvailable` list of requests
is processed by the scheduler sequentially until the currently processed request is possible to allocate.

### v0.10.0

- `pciRoot` attribute of DRA device is deprecated and will eventually be removed (current target is v1.0), use `resource.kubernetes.io/pcieRoot` instead.
- health monitoring change: in-container `xpu-smi` is replaced by GRPC-based communications with xpumd: to get operational health monitoring, deploy xpumd into the cluster: https://github.com/intel/xpumanager/blob/v2.x/xpumd/charts/xpumd/README.md
- hardware discovery change: privileged mode is no longer required, xpumd is now the default source of detailed HW information (e.g. GPU local memory amount). Alternatively, if health monitoring is not required, privileged mode can be used to allow GPU DRA driver query HW details directly from the devices. If neither health-monitoring is enabled, nor privileged mode - the discovered devices are announced to the cluster without the HW details (e.g. memory)

### v0.11.0

- added `resource.kubernetes.io/pciBusID` string attribute.
- deprecated `pciAddress` attribute: it will eventually be removed (current target is v1.0), use `resource.kubernetes.io/pciBusID` instead.
- added support for automated switching between DRM (i915, xe) and VFIO (vfio-pci, xe-vfio-pci) Linux kernel drivers (default: enabled) for [KubeVirt support](#kubevirt-support).

### v0.12.0

- added `subDeviceId` and `subVendorId` DRA device string attributes, reflecting `subsystem_device` and `subsystem_vendor` from Linux kernel sysfs respectively.

### v0.13.0

- added `resource.kubernetes.io/numaNode` DRA device int attribute.
- added `firmware_<name>` DRA device string attributes, one per firmware reported by xpumd.
- added `amc` DRA device bool attribute
- added OTLP metrics exporting the information about what GPU is used by what `Pod` through what `ResourceClaim`

## Requesting resources

With Dynamic Resource Allocation the resources are requested in a similar way to how the persistent
storage is requested. The ResourceClaim is an analog of Persistent Volume Claim, and it is used for
scheduling Pods to nodes based on the GPU resource availability. It provide access to GPU devices
in Pod's containers.

### Basic use case: Pod needs a GPU

The simplest way to start using Intel GPU resource driver is to create a ResourceClaim, and add it
to Pod spec to be used in container. The scheduler will allocate suitable GPU resource from respective
ResourceSlice that was published by the Intel GPU resource driver.

```yaml
apiVersion: resource.k8s.io/v1
kind: ResourceClaim
metadata:
  name: claim1
spec:
  devices:
    requests:
    - name: gpu
      exactly:
        deviceClassName: gpu.intel.com
---
apiVersion: v1
kind: Pod
metadata:
  name: test-claim
spec:
  restartPolicy: Never
  containers:
  - name: with-resource
    image: registry.k8s.io/e2e-test-images/busybox:1.29-2
    command: ["sh", "-c", "ls -la /dev/dri/ && sleep 60"]
    resources:
      claims:
      - name: resource
  resourceClaims:
  - name: resource
    resourceClaimName: claim1
```

Two important sections in above Pod spec are:
- `resourceClaims` - all ResourceClaims that the Pod will use, need to be here
- `claims` - is the new section in container's `resources` section. If the container
  needs to use a ResourceClaim - the Claim needs to be listed in this section for
  that container.

In this example:
- the ResourceClaim `claim1` is created;
- the Pod `test-claim` declares that:
  - it will use Resource Claim `claim1`;
  - the container named `with-resource` will be using the resources allocated to the Resource Claim
    `claim1`.

### Requesting DRA-managed accelerators through extended resources

Starting K8s v1.34 it is possible to request resources managed by DRA driver without creating a
ResourceClaim, through `resources` section of workload definition. This requires
`DRAExtendedResources` [feature gate](../CLUSTER_SETUP.md#useful-and-required-featuregates) to be
 enabled.

If this feature is enabled in the cluster, ensure that `enableDRAExtendedResources` is set in the Helm
chart values during the installation, or that
[respective line](../../deployments/gpu/base/device-class.yaml#L11) is uncommented in yaml when
installing from the from sources.

To check if this feature is enabled and successfully activated, check if DeviceClass has
`Extended Resource Name`:
```shell
kubectl describe deviceclass/gpu.intel.com
```

See [workload example](../../deployments/gpu/examples/deployment-extended-resources.yaml).

Starting K8s v1.35, it is also possible to request DRA driver-managed resource implicitly,
based on the DRA driver name, even if the latter lacks `extendedResourceName` setting.
See [example](../../deployments/gpu/examples/deployment-extended-resources-implicit.yaml)

### Device Class

Intel GPU resource driver provides following device classes:
- `gpu.intel.com`
- `gpu-vfio.intel.com`

### Advanced use cases

#### Creation of Resource Claim

There are two ways to create a Resource Claim:
- creating it explicitly as a `ResourceClaim` object
- letting K8s generate Resource Claim from existing `ResourceClaimTemplate` when the Pod is created

When referencing ResourceClaim in Pod spec - the claim has to exist.

When Pod spec references a ResourceClaimTemplate, a new ResourceClaim will be generated for every
entry in Pod spec `resourceClaims` section. In this case every generated claim will have separate GPU
resources allocated the same way that different existing ResourceClaims would.

The only difference between a standalone ResourceClaim, and one generated from a template, is that generated
Resource Claims are deleted when the Pod is deleted, while the standalone Resource Claims stay
and needs explicit deletion.

Example of Pod with generated Resource Claim:
```YAML
apiVersion: resource.k8s.io/v1
kind: ResourceClaimTemplate
metadata:
  name: claim1
spec:
  spec:
    devices:
      requests:
      - name: gpu
        exactly:
          deviceClassName: gpu.intel.com
---
apiVersion: v1
kind: Pod
metadata:
  name: test-inline-claim
spec:
  restartPolicy: Never
  containers:
  - name: with-resource
    image: registry.k8s.io/e2e-test-images/busybox:1.29-2
    command: ["sh", "-c", "ls -la /dev/dri/ && sleep 60"]
    resources:
      claims:
      - name: resource
  resourceClaims:
  - name: resource
    resourceClaimTemplateName: claim1
```

#### Customizing resources request

ResourceClaim device request can be customized. `count` field specifies how many devices are needed.
'selectors' is a [CEL](https://github.com/google/cel-spec) filter to narrow down allocation to desired GPUs. For instance, amount of
memory should be at least 16Gi. The attributes and capacity properties of the GPU can be used in CEL.

Example of Resource Claim requesting 2 GPUs with at least 16 Gi of local memory each:
```yaml
apiVersion: resource.k8s.io/v1
kind: ResourceClaimTemplate
metadata:
  name: claim1
spec:
  spec:
    devices:
      requests:
      - name: gpu
        exactly:
          deviceClassName: gpu.intel.com
          count: 2
          selectors:
            - cel:
              expression: device.capacity["gpu.intel.com"].memory.compareTo(quantity("16Gi")) >= 0
```

### Sharing a GPU between Pods

A GPU can be used by several Pods at the same time by time-slicing it. Every workload gets access to the whole GPU.
Sharing is off by default. To enable it, start the driver with '--max-gpu-shares' set to the maximum number of ResourceClaims that may share a single GPU.

```bash
helm install ... --set kubeletPlugin.sharing.maxShares=4
```

This makes the driver announce its GPUs as devices that allow multiple allocations, where the
`millicores` capacity is what the claims consume: 1000 millicores is a whole GPU, and with
`maxShares=4` the smallest share a claim can get is 250 millicores. It requires the
`DRAConsumableCapacity` [feature gate](../CLUSTER_SETUP.md#useful-and-required-featuregates),
which is enabled by default since K8s v1.36.

A claim that does not request `millicores` consumes all of them and gets the GPU for its exclusive
use, so existing ResourceClaims keep working as before, and sharing is requested:

```yaml
apiVersion: resource.k8s.io/v1
kind: ResourceClaimTemplate
metadata:
  name: shared-gpu
spec:
  spec:
    devices:
      requests:
      - name: gpu
        exactly:
          deviceClassName: gpu.intel.com
          capacity:
            requests:
              millicores: 250
```

## GPU monitor deployment

GPU monitor deployment ResourceClaim must specify `allocationMode: All` and `adminAccess: true` in `requests` (see [Monitor pod example](../../deployments/gpu/examples/monitor-pod-inline.yaml).

Unlike with normal GPU ResourceClaims:
* Monitor deployment gets access to all GPU devices on a node, their MEI and AMC interfaces.
* `adminAccess` ResourceClaim allocations are not counted by scheduler as consumed resource, and can be allocated to workloads

## Health monitoring support

Starting from v0.10.0 GPU DRA driver supports health monitoring with `-m` command-line parameter
(disabled in default deployments/ configuration, enabled by default in the [Helm chart](../../charts/intel-gpu-resource-driver/))
through [XPUM Daemon](https://github.com/intel/xpumanager/tree/v2.x/xpumd). When it deems GPU accelerator as unhealthy,
`health` field for corresponding device in `ResourceSlice` is set as `false`. Additionally, if `DRADeviceTaints`
feature gate is enabled in the cluster, health category [DeviceTaint](https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/#device-taints-and-tolerations) will be added to the unhealthy device's entry in `ResourceSlice`, preventing
workload Pods from using such GPU unless they have toleration specified in the `ResourceClaim`.

This feature was first introduced in K8s v1.33, it allows scheduler to handle ResourceSlice devices
similarly to how K8s Node Taints and Tolerations allow. Cluster admins can also create standalone
DeviceTaintRule to prevent workloads being scheduled and / or executed on a particular GPU.

### Survivability mode

When the firmware of a GPU is broken, the Linux kernel driver probes the device in the so called
survivability mode: no DRM devices are registered for the GPU, and the only thing that can be done
with the device is reflashing its firmware through its MEI device. The GPU DRA driver detects this
from the presence of the `/sys/bus/pci/devices/<pci-address>/survivability_mode` file, which the
kernel driver creates only when the mode is active.

Such GPU is still published in the `ResourceSlice`, with `health` attribute `Unhealthy` and a
`health-Survivability` `DeviceTaint` (`NoExecute` effect), so that the cluster can tell why the
device cannot be used, and so that workloads are not scheduled to it. No CDI device is created for
such GPU, as it has no DRM devices, only its MEI device is announced as a CDI device
(`intel.com/gpu-mei`). When such GPU is allocated to a Pod that tolerates the taint, the Pod gets
the MEI device node (`/dev/meiX`) of the GPU, which allows reflashing the firmware.

The taint is removed, and the DRM devices are picked up, when the kernel driver re-probes the device
after a successful firmware reflashing.

## [KubeVirt](https://github.com/kubevirt/enhancements/blob/main/veps/sig-compute/10-dra-devices/vep.md) support: using GPU in VM in a PCI passthrough mode

Starting [version v1.8.3](https://github.com/kubevirt/kubevirt/releases/v1.8.3), KubeVirt has
experimental / alpha support for DRA-backed GPU allocation. This requires:

- enabling `GPUsWithDRA` [FeatureGate in KubeVirt](https://kubevirt.io/user-guide/cluster_admin/activating_feature_gates/). Starting v1.9.0, this is enabled by default.
- Kubernetes v1.36+, because of [the feature](https://github.com/kubernetes/enhancements/blob/master/keps/sig-node/5304-dra-attributes-downward-api/README.md) (enabled by default)
- Intel(R) GPU DRA driver >= `v0.11.0`

`-b | --manage-binding` parameter (default: enabled) enables automated switching between
DRM (i915, xe) and VFIO (vfio-pci, xe-vfio-pci) Linux kernel drivers with based on the `DeviceClass`.
See [example Pod YAML](../../deployments/gpu/examples/kubevirt-vmi-inline-gpu.yaml)

When the active binding management is enabled, and a `gpu-vfio.intel.com` `DeviceClass` device
is requested in the `ResourceClaim`, the GPU device will be unbound from the DRM kernel driver
and bound to the respective VFIO kernel driver during preparation, to be used in the virtual machine
in the PCI passthrough mode. This is supported for both: whole GPU allocations and SR-IOV Virtual
Function (VFs) PCI devices. Likewise, the GPU device will be unbound from VFIO kernel driver, and
bound to the respective DRM kernel driver when `gpu.intel.com` `DeviceClass` was specified
in the `ResourceClaim` for a regular (non-VM) container workload.

To prevent the GPU DRA driver fom switching the GPU kernel driver, set `-b | --manage-binding` to false
in `DaemonSet` `command` or `args` (or set `MANAGE_BINDING=false` environment variable).
In this case, both [DeviceClasses](../../deployments/gpu/base/device-class.yaml) need to have a `driver`
selector to prevent the scheduler from allocating a GPU bound to an incompatible driver.

When deploying the [helm chart](../../charts/intel-gpu-resource-driver/), use `--set kubeletPlugin.manageBinding.enabled=false`.
During the non-Helm deployment, use `deployments/gpu/overlays/manage-binding-disabled`
[kustomize](https://kubernetes.io/docs/tasks/manage-kubernetes-objects/kustomization/#bases-and-overlays)
overlay, or uncomment the selector manually in the [DeviceClasses](../../deployments/gpu/base/device-class.yaml) YAML file.

## OTLP telemetry exporter

Starting v0.13.0 Intel GPU DRA driver includes OpenTelemetry metrics exporter (disabled by default).
To enable it, use `--otlp-metrics` in the DaemonSet. [See more in a standalone doc](TELEMETRY.md)

## Known issues
- `adminAccess` resource requests were treated by the kube-scheduler as consuming capacity since v1.34, if the GPU sharing is enabled. Fixed in versions:
  - [v1.37.4](https://github.com/kubernetes/kubernetes/blob/master/CHANGELOG/CHANGELOG-1.37.md#bug-or-regression)
  - [v1.36.7](https://github.com/kubernetes/kubernetes/blob/master/CHANGELOG/CHANGELOG-1.36.md#bug-or-regression)
  - [v1.35.12](https://github.com/kubernetes/kubernetes/blob/master/CHANGELOG/CHANGELOG-1.35.md#bug-or-regression)
- In K8s v1.34.0 - v1.34.1 the kubelet might lose GRPC connection to a DRA driver after 30 minutes
  of inactivity. To prevent this situation, enable `ResourceHealthStatus` feature-gate in Kubelet
  and api-server.
- In K8s v1.34-0 - v1.34.1 the Device Taint Eviction Controller can evict a Pod with a
  DeviceTaintToleration immediately after successful scheduling. Solution is to upgrade the cluster
  to a newer K8s version.
