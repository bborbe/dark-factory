// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package specwatcher

// SpecInScopeForTest exposes the internal specInScope predicate for tests.
func SpecInScopeForTest(w SpecWatcher, specPath string) bool {
	return w.(*specWatcher).specInScope(specPath)
}
