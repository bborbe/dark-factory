// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package git_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/bborbe/dark-factory/pkg/git"
)

// Regression: `git fetch` updates origin/<branch> but not the local branch, so a
// run that starts on a stale local branch commits on top of an ancestor of the
// remote tip and its push is rejected as non-fast-forward — the failure recorded
// as `! [rejected] HEAD -> test/spec-040-order-run2 (non-fast-forward)`.
var _ = Describe("Brancher FastForwardToOrigin", func() {
	var (
		ctx         context.Context
		originDir   string
		repoDir     string
		originalDir string
		brancher    git.Brancher
	)

	gitIn := func(dir string, args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), string(out))
		return strings.TrimSpace(string(out))
	}

	writeIn := func(rel, content string) {
		Expect(os.WriteFile(filepath.Join(repoDir, rel), []byte(content), 0o600)).To(Succeed())
	}

	BeforeEach(func() {
		ctx = context.Background()

		var err error
		originalDir, err = os.Getwd()
		Expect(err).NotTo(HaveOccurred())

		originDir = filepath.Join(GinkgoT().TempDir(), "origin.git")
		repoDir = filepath.Join(GinkgoT().TempDir(), "work")
		Expect(os.MkdirAll(originDir, 0o750)).To(Succeed())
		Expect(os.MkdirAll(repoDir, 0o750)).To(Succeed())

		gitIn(originDir, "init", "--bare", "-b", "master", ".")
		gitIn(repoDir, "init", "-b", "master", ".")
		gitIn(repoDir, "config", "user.email", "test@example.com")
		gitIn(repoDir, "config", "user.name", "Test User")
		writeIn("a.txt", "a\n")
		gitIn(repoDir, "add", ".")
		gitIn(repoDir, "commit", "-m", "A")
		gitIn(repoDir, "remote", "add", "origin", originDir)
		gitIn(repoDir, "push", "-u", "origin", "master")

		// origin/feature advances to B while the local branch is rewound to A.
		gitIn(repoDir, "checkout", "-b", "feature")
		writeIn("b.txt", "b\n")
		gitIn(repoDir, "add", ".")
		gitIn(repoDir, "commit", "-m", "B")
		gitIn(repoDir, "push", "-u", "origin", "feature")
		gitIn(repoDir, "reset", "--hard", "master")
		gitIn(repoDir, "fetch", "origin")

		Expect(os.Chdir(repoDir)).To(Succeed())
		brancher = git.NewBrancher()
	})

	AfterEach(func() {
		if originalDir != "" {
			Expect(os.Chdir(originalDir)).To(Succeed())
		}
	})

	It("advances a branch that is behind origin", func() {
		Expect(brancher.FastForwardToOrigin(ctx, "feature")).To(Succeed())
		Expect(gitIn(repoDir, "rev-parse", "feature")).
			To(Equal(gitIn(repoDir, "rev-parse", "origin/feature")))
	})

	It("refuses to rewrite a diverged branch", func() {
		writeIn("c.txt", "c\n")
		gitIn(repoDir, "add", ".")
		gitIn(repoDir, "commit", "-m", "C")
		localTip := gitIn(repoDir, "rev-parse", "feature")

		err := brancher.FastForwardToOrigin(ctx, "feature")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("Not possible to fast-forward"))
		Expect(gitIn(repoDir, "rev-parse", "feature")).To(Equal(localTip))
	})

	It("turns the recorded non-fast-forward rejection into a clean push", func() {
		base := gitIn(repoDir, "rev-parse", "HEAD")

		// Red state: commit on the behind local branch, push → rejected.
		writeIn("c.txt", "c\n")
		gitIn(repoDir, "add", ".")
		gitIn(repoDir, "commit", "-m", "C")
		rejected := exec.Command("git", "push", "origin", "feature")
		rejected.Dir = repoDir
		out, err := rejected.CombinedOutput()
		Expect(err).To(HaveOccurred(), "expected a rejection, got: %s", string(out))
		Expect(string(out)).To(ContainSubstring("non-fast-forward"))

		// Green state: rewind, fast-forward, commit, push → accepted.
		gitIn(repoDir, "reset", "--hard", base)
		Expect(brancher.FastForwardToOrigin(ctx, "feature")).To(Succeed())

		writeIn("d.txt", "d\n")
		gitIn(repoDir, "add", ".")
		gitIn(repoDir, "commit", "-m", "D")
		gitIn(repoDir, "push", "origin", "feature")
		Expect(gitIn(repoDir, "rev-parse", "feature")).
			To(Equal(gitIn(repoDir, "rev-parse", "origin/feature")))
	})
})
