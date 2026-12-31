// The roles of a VM's disks.
//
// The host gives each disk its role as the disk's serial, and the guest finds its disks by
// serial, never by the order in which they appear; instances and the builder VM have roles of
// their own.
//
// Key responsibilities:
//
//   - Instances: [DiskImage], the read-only root; [DiskOverlay], the changes outside the home;
//     [DiskWork], /work, the dev user's home layer and the SSH host key; [DiskSwap], the swap.
//   - Builder VM: [DiskBuilder], its read-only root; [DiskCache], the org's build cache;
//     [DiskOutput], the built image's root file system.

package protocol

// Disk roles of an instance.
const (
	// DiskImage is the project image, the read-only root file system.
	DiskImage = "image"
	// DiskOverlay holds the instance's changes outside the home.
	DiskOverlay = "overlay"
	// DiskWork holds /work, the dev user's home layer and the SSH host key.
	DiskWork = "work"
	// DiskSwap is the instance's swap, which is new at every start. An instance whose minimum is its
	// recommended memory has none.
	DiskSwap = "swap"
)

// Disk roles of the builder VM.
const (
	// DiskBuilder is the builder disk, the builder's read-only root.
	DiskBuilder = "builder"
	// DiskCache is the org's build cache, Buildah's storage.
	DiskCache = "cache"
	// DiskOutput receives the built image's root file system.
	DiskOutput = "output"
)
