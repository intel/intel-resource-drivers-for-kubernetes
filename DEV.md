Contents:
* [Runtime](#runtime)
* [Enable CDI in Containerd](#enable-cdi-in-containerd)
* [Generated source code](#generated-source-code)
  * [Required tools](#required-tools)


# Runtime

Runtime needs to have CDI injection support

- CRI-O: 1.23+, enabled by default.
- Containerd: v1.7+, disabled by default.

## Enable CDI in Containerd

Containerd config file should have `enable_cdi` and `cdi_spec_dirs`. Example `/etc/containerd/config.toml`:
```
version = 2
[plugins]
  [plugins."io.containerd.grpc.v1.cri"]
    enable_cdi = true
    cdi_spec_dirs = ["/etc/cdi", "/var/run/cdi"]
```

### Determine your go binaries location from `go install --help`, quote:
> Executables are installed in the directory named by the GOBIN environment
> variable, which defaults to $GOPATH/bin or $HOME/go/bin if the GOPATH
> environment variable is not set. Executables in $GOROOT
> are installed in $GOROOT/bin or $GOTOOLDIR instead of $GOBIN.

### Way 1 : install tools with Go:

#### Add Go binaries directory to PATH
Add this to the end of your `$HOME/.bashrc`:
```bash
export PATH="<go binaries dir>:$PATH"
```

#### install tools
```bash
GO111MODULE=on go install sigs.k8s.io/controller-tools/cmd/controller-gen@latest
GO111MODULE=on go install k8s.io/code-generator/cmd/client-gen@latest
```

### Way 2 : clone and build it:
```bash
git clone https://github.com/kubernetes-sigs/controller-tools.git
cd controller-tools
go build ./cmd/controller-gen
cd -
git clone https://github.com/kubernetes/code-generator.git
cd code-generator
go build ./cmd/client-gen
cd -
```

Make them available in PATH, for instance $HOME/go/bin:
```bash
cp controller-tools/controller-gen code-generator/client-gen $HOME/go/bin
# ensure it's in the path. You may want to add export to $HOME/.bashrc
echo $PATH | grep -q $HOME/go/bin || export PATH=$HOME/go/bin:$PATH
```
# Go modules and `go install`

The **`go.mod` must not gain any `replace` directives**. `go install <pkg>@<version>` refuses
to build a module whose `go.mod` replaces anything, so a single `replace` there breaks
```shell
go install github.com/intel/intel-resource-drivers-for-kubernetes/cmd/qat-showdevice@qat-v0.4.4
```
and the equivalent for every other command in the module. The `noreplace` target, part of
`make lint`, guards against this.

The gaudi module keeps its `replace github.com/intel/intel-resource-drivers-for-kubernetes => ../../`
— that is how it resolves the parent module without a published version, and it only affects builds
of that module. The consequence is that `kubelet-gaudi-plugin` cannot be installed with
`go install`; build it from a clone with `make gaudi` instead. Removing that `replace` would mean
publishing the root module as a versioned dependency of the gaudi module and bumping it on every
release, so the tradeoff is deliberate.

# Running tests

```shell
$ make test
```

Tests provide coverage data. If you need to see the coverage report, just run Make target for needed
coverage target, e.g.

```
make qat-coverage
```
