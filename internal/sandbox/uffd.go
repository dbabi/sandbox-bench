package sandbox

// PageServer is implemented by sandboxes whose guest memory the harness can serve on
// demand through userfaultfd, as firecracker-restore-uffd does.
type PageServer interface {
	// PagesServed counts the pages copied into the guest so far: one for each guest page
	// touched since the restore. It is 0 for a sandbox that the harness does not serve.
	PagesServed() int64
}
