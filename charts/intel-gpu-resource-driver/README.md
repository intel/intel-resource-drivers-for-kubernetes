# Dynamic Resource Allocation (DRA) Intel GPU Driver Helm Chart

## The chart installs GPU resource driver:

- [GPU](https://github.com/intel/intel-resource-drivers-for-kubernetes/tree/main/doc/gpu/README.md)

More info: [Intel Resource Drivers for Kubernetes](https://github.com/intel/intel-resource-drivers-for-kubernetes/tree/main)


## Installing the chart

```console
helm install \
    --namespace "intel-gpu-resource-driver" \
    --create-namespace \
    intel-gpu-resource-driver oci://ghcr.io/intel/intel-gpu-resource-driver-chart
```

> [!NOTE]
> Starting v0.10.0, [XPUM Daemon](https://github.com/intel/xpumanager/tree/v2.x/xpumd) is used for GPU health monitoring and device details discovery.
> Health monitoring is enabled in the chart by default, but the xpumd dependency is not deployed by default (`xpumdEnabled=false`).
> Install xpumd separately, set `xpumdEnabled=true`, or disable health monitoring with `kubeletPlugin.healthMonitoring.enabled=false`.


> [!NOTE]
> For Kubernetes clusters using [Pod Security Standards](https://kubernetes.io/docs/concepts/security/pod-security-standards/),
> pre-create the namespace with the respective label allowing to use HostPath Volumes:

```console
kubectl create namespace intel-gpu-resource-driver
kubectl label --overwrite namespace intel-gpu-resource-driver pod-security.kubernetes.io/enforce=privileged
helm install \
    --namespace intel-gpu-resource-driver \
    intel-gpu-resource-driver oci://ghcr.io/intel/intel-gpu-resource-driver-chart
```

## Uninstalling the chart
```console
helm uninstall intel-gpu-resource-driver --namespace intel-gpu-resource-driver
```
(Optional) Delete the namespace:
```console
kubectl delete ns intel-gpu-resource-driver
```

## Configuration
See [Customizing the Chart Before Installing](https://helm.sh/docs/intro/using_helm/#customizing-the-chart-before-installing). To see all configurable options with detailed comments:

```console
helm show values oci://ghcr.io/intel/intel-gpu-resource-driver-chart
```

You may also run `helm show values` on this chart's dependencies for additional options.

| Key | Type | Default | Comment |
|-----|------|---------|---------|
| image.repository | string | `ghcr.io/intel` ||
| image.name | string | `intel-gpu-resource-driver` ||
| image.pullPolicy | string | `IfNotPresent` | Change to `Always` if using `devel` `image.tag` |
| image.tag | string | `v0.13.0` ||
| kubeletPlugin.healthMonitoring.enabled | bool | `true` | Enable GPU details discovery and health monitoring with [xpumd](https://github.com/intel/xpumanager/tree/v2.x/xpumd). Also see [health monitoring](../../doc/gpu/USAGE.md#health-monitoring-support). |
| kubeletPlugin.privileged | bool | `false` | Enable an alternative method for discovering GPU details when health monitoring is disabled. |
| kubeletPlugin.manageBinding.enabled | bool | `true` | Enable dynamic switching between DRM and VFIO-PCI kernel drivers. |
| kubeletPlugin.resources | object | `{}` | Compute resource requests/limits for the kubelet-plugin container. |
| kubeletPlugin.extraArgs | string | `""` | Extra whitespace-separated command line arguments for the kubelet-plugin container, for example `"-v 5"`. |
| kubeletPlugin.sharing.maxShares | int | `1` | Maximum number of ResourceClaims that can share a GPU. Requires the `DRAConsumableCapacity` feature gate. |
| kubeletPlugin.otlpMetrics.enabled | bool | `false` | Enable GPU preparations OTLP metric exporting. |
| kubeletPlugin.otlpMetrics.endpoint | string | `http://otel-collector.default.svc.cluster.local:4318` | [OTEL_EXPORTER_OTLP_ENDPOINT](https://opentelemetry.io/docs/languages/sdk-configuration/otlp-exporter/#otel_exporter_otlp_endpoint) env var, defines where the metrics are sent. |
| kubeletPlugin.otlpMetrics.protocol | string | `http/protobuf` | [OTEL_EXPORTER_OTLP_PROTOCOL env var](https://opentelemetry.io/docs/languages/sdk-configuration/otlp-exporter/#otel_exporter_otlp_protocol), defines the metrics transport. |
| xpumdEnabled | bool | `false` | Deploy the xpumd dependency as part of this Helm release. Requires health monitoring to be enabled. If `false` while health monitoring is enabled, install xpumd separately. |

## Deploying to RedHat OpenShift Container Platform

### OpenShift 4.20
```console
helm install \
    --set openshift.enabled=true \
    --set openshift.version=4.20 \
    --namespace "intel-gpu-resource-driver" \
    --create-namespace \
    intel-gpu-resource-driver oci://ghcr.io/intel/intel-gpu-resource-driver-chart
```

### OpenShift 4.21+
The default value for `openshift.version` is `4.21`, so specifying a version is not necessary. Older versions than 4.20 are not supported.

```console
helm install \
    --set openshift.enabled=true \
    --namespace "intel-gpu-resource-driver" \
    --create-namespace \
    intel-gpu-resource-driver oci://ghcr.io/intel/intel-gpu-resource-driver-chart
```

> [!NOTE]
> Chart contains SecurityContextConstraints, which requires cluster admin privileges. Ensure the chart is installed by the cluster admin.


### Health monitoring

The [Helm chart](../../charts/intel-gpu-resource-driver) controls health monitoring with two values:

| Value | Default | Effect |
|-------|---------|--------|
| `kubeletPlugin.healthMonitoring.enabled` | `true` | run the GPU DRA driver with `-m` parameter, requires xpumd |
| `xpumdEnabled` | `false` | deploy the [xpumd](https://github.com/intel/xpumanager/blob/v2.x/xpumd/charts/xpumd/README.md) chart as a dependency together with the GPU DRA driver |

When health monitoring is enabled (default), xpumd must be present in the cluster, either deployed by this
chart (`xpumdEnabled=true`) or installed separately. If it is enabled but xpumd is not reachable,
the kubelet-plugin exits about 5 minutes after start.

xpumd monitors GPUs through a DRA `adminAccess` ResourceClaim, so the namespace it runs in must be
labeled `resource.kubernetes.io/admin-access=true`. Pre-create and label that namespace before
installing:

```console
kubectl create namespace intel-gpu-resource-driver
kubectl label namespace intel-gpu-resource-driver resource.kubernetes.io/admin-access=true
```

With `xpumdEnabled=true` xpumd runs in the release namespace above. To install xpumd separately
instead, follow the [xpumd chart documentation](https://github.com/intel/xpumanager/blob/v2.x/xpumd/charts/xpumd/README.md) (deploy with `gpuAccess=dra`) and label its namespace the same way.
