// Package permtest lets tests check that lacia keeps a file from other
// people, as each OS keeps it. Unix has permission bits; Windows keeps who
// may read a file in its access list, and Go reads the bits as 0666 or
// 0777 for every file there.
package permtest

import "os"

// Check returns nil when path has the permission bits want on Unix. On
// Windows, a want that gives nothing to the group and others means that
// the file is the user's (disk.Private); any other want is not checked.
func Check(path string, want os.FileMode) error { return check(path, want) }
