//go:build !linux

// The checks of the host on systems other than Linux.
//
// Caspian has no backend there yet, so the checks of KVM, the host kernel and virtiofsd fail,
// saying that phase 1 runs on Linux with KVM only.
//
// Key responsibilities:
//
//   - Checks: KVM, the host kernel and virtiofsd fail with the message that phase 1 of Caspian runs
//     on Linux with KVM only.
//   - virtiofsd: [VirtiofsdVersion] finds no version and no path.

package doctor

// notLinux explains why the host checks fail.
const notLinux = "phase 1 of Caspian runs on Linux with KVM only"

// checkKVM fails: there is no KVM.
func checkKVM() Finding { return Finding{Failure, "KVM", notLinux} }

// checkHostKernel fails: the host is not Linux.
func checkHostKernel() Finding { return Finding{Failure, "host kernel", notLinux} }

// VirtiofsdVersion finds nothing: virtiofsd is Linux only.
func VirtiofsdVersion() (version, path string) { return "", "" }

// checkVirtiofsd fails: virtiofsd is Linux only.
func checkVirtiofsd() Finding { return Finding{Failure, "virtiofsd", notLinux} }
