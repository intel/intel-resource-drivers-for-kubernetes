# Telemetry support

Available metrics include GPU, `Pod` and `ResourceClaim` information. They are exported through OTLP
and can be sent to any OTLP-compatible receiver endpoint. Three main metrics destinations are:
- [OpenTelemetry-collector](https://opentelemetry.io/docs/collector/) (default)
- [XPUM Daemon](https://github.com/intel/xpumanager/blob/main/xpumd/docs/OTEL_STACK.md)
- [Prometheus](https://github.com/prometheus-community/helm-charts/tree/main/charts/kube-prometheus-stack) - recent versions include OTLP-receiver endpoint, although it is disabled by default

> [!CAUTION]
> This guide is for demonstration purposes only. For production deployments,
> consider security, scaling, and reliability aspects. See
> [configuration best practices](https://opentelemetry.io/docs/security/config-best-practices/).

# Enabling and configuring the feature

To enable metrics export, kubelet-plugin `--otlp-metrics` parameter is required in the DaemonSet.
When installing the DRA driver with Helm, set `kubeletPlugin.otlpMetrics.enabled` value to `true`,
or edit the DaemonSet after the driver was already deployed, and add the CLI argument.

The exporter configuration requires two environment variables - where to send the metrics and how:
- `OTEL_EXPORTER_OTLP_PROTOCOL`: typically `grpc` or `http/protobuf`
- `OTEL_EXPORTER_OTLP_ENDPOINT`: e.g. `unix:///run/xpumd/otlp-grpc.sock` for node-local communication, or `http://otel-collector.default.svc.cluster.local:4318` for remote service communication

See also the variety of other supported variables for OpenTelemetry exporter in the [official documentation](https://opentelemetry.io/docs/languages/sdk-configuration/otlp-exporter/#otel_exporter_otlp_endpoint).

This guide will focus on providing metrics through OpenTelemetry Collector to Prometheus this time.
Leter there will be updates with examples for using other two metrics destinations.

## OpenTelemetry Collector

See also, [official installation doc](https://opentelemetry.io/docs/collector/install/kubernetes/)

### Deploy Upstream OpenTelemetry Collector with Helm

Add the OpenTelemetry Helm repository:

```bash
helm repo add open-telemetry https://open-telemetry.github.io/opentelemetry-helm-charts
helm repo update
```

Create a values file for the upstream collector (`otel-collector-values.yaml`):

```yaml
mode: deployment

image:
  repository: otel/opentelemetry-collector-k8s

config:
    receivers:
      otlp:
        protocols:
          grpc:
            endpoint: 0.0.0.0:4317
          http:
            endpoint: 0.0.0.0:4318
    processors:
      memory_limiter:
        # 80% of maximum memory up to 2G
        limit_mib: 1500
        # 25% of limit up to 2G
        spike_limit_mib: 512
        check_interval: 5s
    extensions:
      zpages: {}
      health_check: {}
    exporters:
      # forward telemetry to the Prometheus
      otlp_http:
        endpoint: "http://prometheus-kube-prometheus-prometheus.monitoring.svc.cluster.local:9090/api/v1/otlp"
        tls:
          insecure: true
        sending_queue:
          num_consumers: 4
          queue_size: 100
        retry_on_failure:
          enabled: false
    service:
      extensions: [zpages,health_check]
      pipelines:
        traces/1:
          receivers: [otlp]
          processors: [memory_limiter]
          exporters: [otlp_http]
        metrics/1:
          receivers: [otlp]
          processors: [memory_limiter]
          exporters: [otlp_http]
```

Deploy the upstream collector:

```bash
helm install otel-collector open-telemetry/opentelemetry-collector -f otel-collector-values.yaml
```

Now, when OpenTelemetry Collector will start, the DRA driver will send the metrics to it, and the collector
will forward the metrics to the Prometheus.

## Install Prometheus-Grafana stack

Admin API has to be enabled, as well as OTLP receiver.

```shell
helm install -n monitoring --create-namespace \
--set prometheus.prometheusSpec.enableAdminAPI=true \
--set prometheus.prometheusSpec.enableOTLPReceiver=true \
prometheus oci://ghcr.io/prometheus-community/charts/kube-prometheus-stack
```

## Validate the Setup

To query metrics from the Prometheus endpoint in Grafana, expose Grafana's UI port:

```bash
kubectl port-forward --namespace monitoring svc/prometheus-grafana 3080:80 --address 0.0.0.0
```

Now login into Grafana, using node IP address and port `3080` from the command above, then swith to `explore` section,
and query the Prometheus for `com_intel_gpu_device_pod` metric, example output:

```
com_intel_gpu_device_pod{com_intel_gpu_admin_access="false",job="gpu.intel.com",k8s_node_name="arrow",pci_bdf="0000:00:02.0"}
com_intel_gpu_device_pod{com_intel_gpu_admin_access="false",job="gpu.intel.com",k8s_node_name="arrow",pci_bdf="0000:04:00.0"}
```
