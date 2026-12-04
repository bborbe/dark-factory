// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package spec_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	libtime "github.com/bborbe/time"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/bborbe/dark-factory/mocks"
	"github.com/bborbe/dark-factory/pkg/notifier"
	"github.com/bborbe/dark-factory/pkg/prompt"
	"github.com/bborbe/dark-factory/pkg/spec"
)

// writePrompt writes a minimal prompt .md file with the given status and spec fields.
func writePrompt(path, status, specID string) {
	fm := fmt.Sprintf("---\nstatus: %s\n", status)
	if specID != "" {
		fm += fmt.Sprintf("spec: %s\n", specID)
	}
	fm += "---\n# Test\n\nContent.\n"
	Expect(os.WriteFile(path, []byte(fm), 0600)).To(Succeed())
}

// writeSpec writes a minimal spec .md file with the given status.
func writeSpec(path, status string) {
	content := fmt.Sprintf("---\nstatus: %s\n---\n# Spec\n\nDescription.\n", status)
	Expect(os.WriteFile(path, []byte(content), 0600)).To(Succeed())
}

var _ = Describe("Load", func() {
	var ctx context.Context
	var dir string

	BeforeEach(func() {
		ctx = context.Background()
		var err error
		dir, err = os.MkdirTemp("", "spec-load-*")
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		_ = os.RemoveAll(dir)
	})

	Context("with valid frontmatter", func() {
		It("parses the status correctly", func() {
			path := filepath.Join(dir, "019-native.md")
			writeSpec(path, "approved")

			sf, err := spec.Load(ctx, path, libtime.NewCurrentDateTime())
			Expect(err).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal("approved"))
			Expect(sf.Name).To(Equal("019-native"))
			Expect(sf.Path).To(Equal(path))
		})
	})

	Context("without frontmatter", func() {
		It("returns empty status", func() {
			path := filepath.Join(dir, "no-fm.md")
			Expect(
				os.WriteFile(path, []byte("# Just a title\n\nNo frontmatter here.\n"), 0600),
			).To(Succeed())

			sf, err := spec.Load(ctx, path, libtime.NewCurrentDateTime())
			Expect(err).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal(""))
			Expect(sf.Name).To(Equal("no-fm"))
		})
	})
})

var _ = Describe("SetStatus and Save", func() {
	var ctx context.Context
	var dir string

	BeforeEach(func() {
		ctx = context.Background()
		var err error
		dir, err = os.MkdirTemp("", "spec-save-*")
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		_ = os.RemoveAll(dir)
	})

	It("roundtrips status correctly", func() {
		path := filepath.Join(dir, "001-spec.md")
		writeSpec(path, "draft")

		sf, err := spec.Load(ctx, path, libtime.NewCurrentDateTime())
		Expect(err).NotTo(HaveOccurred())
		Expect(sf.Frontmatter.Status).To(Equal("draft"))

		sf.SetStatus("approved")
		Expect(sf.Save(ctx)).To(Succeed())

		sf2, err := spec.Load(ctx, path, libtime.NewCurrentDateTime())
		Expect(err).NotTo(HaveOccurred())
		Expect(sf2.Frontmatter.Status).To(Equal("approved"))
	})

	It("preserves the task field across a Save", func() {
		path := filepath.Join(dir, "002-task.md")
		Expect(os.WriteFile(path, []byte(
			"---\nstatus: approved\ntask: b38997a4-7cee-48a3-8646-b65025da25b0\n---\n\n# Spec\n",
		), 0o600)).To(Succeed())

		sf, err := spec.Load(ctx, path, libtime.NewCurrentDateTime())
		Expect(err).NotTo(HaveOccurred())
		Expect(sf.Frontmatter.Task).To(Equal("b38997a4-7cee-48a3-8646-b65025da25b0"))

		sf.SetStatus("prompted")
		Expect(sf.Save(ctx)).To(Succeed())

		sf2, err := spec.Load(ctx, path, libtime.NewCurrentDateTime())
		Expect(err).NotTo(HaveOccurred())
		Expect(sf2.Frontmatter.Task).To(Equal("b38997a4-7cee-48a3-8646-b65025da25b0"))
	})
})

var _ = Describe("Timestamp fields", func() {
	var ctx context.Context
	var dir string
	fixedTime := time.Date(2026, 3, 6, 12, 0, 0, 0, time.UTC)
	fixedStamp := fixedTime.UTC().Format(time.RFC3339)

	BeforeEach(func() {
		ctx = context.Background()
		var err error
		dir, err = os.MkdirTemp("", "spec-ts-*")
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		_ = os.RemoveAll(dir)
	})

	newSpecFile := func() *spec.SpecFile {
		path := filepath.Join(dir, "001-spec.md")
		writeSpec(path, "draft")
		currentDateTime := libtime.NewCurrentDateTime()
		currentDateTime.SetNow(libtime.DateTime(fixedTime))
		sf, err := spec.Load(ctx, path, currentDateTime)
		Expect(err).NotTo(HaveOccurred())
		return sf
	}

	It("SetStatus approved sets Approved timestamp", func() {
		sf := newSpecFile()
		sf.SetStatus("approved")
		Expect(sf.Frontmatter.Approved).To(Equal(fixedStamp))
		Expect(sf.Frontmatter.Status).To(Equal("approved"))
	})

	It("SetStatus approved does NOT overwrite existing Approved timestamp", func() {
		sf := newSpecFile()
		sf.Frontmatter.Approved = "2025-01-01T00:00:00Z"
		sf.SetStatus("approved")
		Expect(sf.Frontmatter.Approved).To(Equal("2025-01-01T00:00:00Z"))
	})

	It("SetStatus prompted sets Prompted timestamp", func() {
		sf := newSpecFile()
		sf.SetStatus("prompted")
		Expect(sf.Frontmatter.Prompted).To(Equal(fixedStamp))
	})

	It("SetStatus verifying sets Verifying timestamp", func() {
		sf := newSpecFile()
		sf.SetStatus("verifying")
		Expect(sf.Frontmatter.Verifying).To(Equal(fixedStamp))
	})

	It("SetStatus completed sets Completed timestamp", func() {
		sf := newSpecFile()
		sf.SetStatus("completed")
		Expect(sf.Frontmatter.Completed).To(Equal(fixedStamp))
	})

	It("MarkVerifying sets Verifying timestamp", func() {
		sf := newSpecFile()
		sf.MarkVerifying()
		Expect(sf.Frontmatter.Verifying).To(Equal(fixedStamp))
		Expect(sf.Frontmatter.Status).To(Equal("verifying"))
	})

	It("MarkCompleted sets Completed timestamp", func() {
		sf := newSpecFile()
		sf.MarkCompleted()
		Expect(sf.Frontmatter.Completed).To(Equal(fixedStamp))
		Expect(sf.Frontmatter.Status).To(Equal("completed"))
	})

	It("SetStatus generating sets Generating timestamp", func() {
		sf := newSpecFile()
		sf.SetStatus("generating")
		Expect(sf.Frontmatter.Generating).To(Equal(fixedStamp))
		Expect(sf.Frontmatter.Status).To(Equal("generating"))
	})

	It("SetStatus generating does NOT overwrite existing Generating timestamp", func() {
		sf := newSpecFile()
		sf.Frontmatter.Generating = "2025-01-01T00:00:00Z"
		sf.SetStatus("generating")
		Expect(sf.Frontmatter.Generating).To(Equal("2025-01-01T00:00:00Z"))
	})

	It("roundtrips all four timestamp fields through Save/Load", func() {
		path := filepath.Join(dir, "002-spec.md")
		writeSpec(path, "draft")

		currentDateTime := libtime.NewCurrentDateTime()
		currentDateTime.SetNow(libtime.DateTime(fixedTime))
		sf, err := spec.Load(ctx, path, currentDateTime)
		Expect(err).NotTo(HaveOccurred())

		sf.Frontmatter.Approved = fixedStamp
		sf.Frontmatter.Generating = fixedStamp
		sf.Frontmatter.Prompted = fixedStamp
		sf.Frontmatter.Verifying = fixedStamp
		sf.Frontmatter.Completed = fixedStamp

		Expect(sf.Save(ctx)).To(Succeed())

		sf2, err := spec.Load(ctx, path, libtime.NewCurrentDateTime())
		Expect(err).NotTo(HaveOccurred())
		Expect(sf2.Frontmatter.Approved).To(Equal(fixedStamp))
		Expect(sf2.Frontmatter.Generating).To(Equal(fixedStamp))
		Expect(sf2.Frontmatter.Prompted).To(Equal(fixedStamp))
		Expect(sf2.Frontmatter.Verifying).To(Equal(fixedStamp))
		Expect(sf2.Frontmatter.Completed).To(Equal(fixedStamp))
	})

	It("loads a spec YAML with generating field correctly", func() {
		path := filepath.Join(dir, "003-spec.md")
		content := "---\nstatus: generating\napproved: \"2026-04-03T09:00:00Z\"\ngenerating: \"2026-04-03T09:00:00Z\"\n---\n# Spec\n"
		Expect(os.WriteFile(path, []byte(content), 0600)).To(Succeed())

		sf, err := spec.Load(ctx, path, libtime.NewCurrentDateTime())
		Expect(err).NotTo(HaveOccurred())
		Expect(sf.Frontmatter.Status).To(Equal("generating"))
		Expect(sf.Frontmatter.Generating).To(Equal("2026-04-03T09:00:00Z"))
	})
})

var _ = Describe("Lister", func() {
	var ctx context.Context
	var dir string
	var lister spec.Lister

	BeforeEach(func() {
		ctx = context.Background()
		var err error
		dir, err = os.MkdirTemp("", "spec-lister-*")
		Expect(err).NotTo(HaveOccurred())
		lister = spec.NewLister(libtime.NewCurrentDateTime(), dir)
	})

	AfterEach(func() {
		_ = os.RemoveAll(dir)
	})

	Describe("Summary", func() {
		It("counts specs by status correctly", func() {
			writeSpec(filepath.Join(dir, "001-a.md"), "draft")
			writeSpec(filepath.Join(dir, "002-b.md"), "draft")
			writeSpec(filepath.Join(dir, "003-c.md"), "approved")
			writeSpec(filepath.Join(dir, "004-d.md"), "prompted")
			writeSpec(filepath.Join(dir, "005-e.md"), "verifying")
			writeSpec(filepath.Join(dir, "006-f.md"), "completed")

			s, err := lister.Summary(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(s.Total).To(Equal(6))
			Expect(s.Draft).To(Equal(2))
			Expect(s.Approved).To(Equal(1))
			Expect(s.Prompted).To(Equal(1))
			Expect(s.Verifying).To(Equal(1))
			Expect(s.Completed).To(Equal(1))
		})

		It("returns empty summary for empty directory", func() {
			s, err := lister.Summary(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(s.Total).To(Equal(0))
		})

		It("returns empty summary for non-existent directory", func() {
			l := spec.NewLister(libtime.NewCurrentDateTime(), "/nonexistent/path")
			s, err := l.Summary(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(s.Total).To(Equal(0))
		})
	})

	Describe("List", func() {
		It("returns all .md files", func() {
			writeSpec(filepath.Join(dir, "001-a.md"), "draft")
			writeSpec(filepath.Join(dir, "002-b.md"), "approved")

			specs, err := lister.List(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(specs).To(HaveLen(2))
		})

		It("ignores non-.md files", func() {
			writeSpec(filepath.Join(dir, "001-a.md"), "draft")
			Expect(
				os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("text"), 0600),
			).To(Succeed())

			specs, err := lister.List(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(specs).To(HaveLen(1))
		})
	})

	Describe("multi-dir NewLister", func() {
		It("aggregates specs from multiple directories", func() {
			dir2, err := os.MkdirTemp("", "spec-lister-dir2-*")
			Expect(err).NotTo(HaveOccurred())
			defer func() { _ = os.RemoveAll(dir2) }()

			writeSpec(filepath.Join(dir, "001-a.md"), "draft")
			writeSpec(filepath.Join(dir2, "002-b.md"), "approved")

			l := spec.NewLister(libtime.NewCurrentDateTime(), dir, dir2)
			specs, err := l.List(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(specs).To(HaveLen(2))
		})

		It("skips missing dirs silently", func() {
			writeSpec(filepath.Join(dir, "001-a.md"), "draft")

			l := spec.NewLister(libtime.NewCurrentDateTime(), "/nonexistent/path", dir)
			specs, err := l.List(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(specs).To(HaveLen(1))
		})
	})
})

var _ = Describe("Status lifecycle model", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = context.Background()
	})

	Describe("AvailableSpecStatuses.Contains", func() {
		It("returns true for known status", func() {
			Expect(spec.AvailableSpecStatuses.Contains(spec.StatusApproved)).To(BeTrue())
		})
		It("returns false for unknown status", func() {
			Expect(spec.AvailableSpecStatuses.Contains(spec.Status("bogus"))).To(BeFalse())
		})
	})

	Describe("String", func() {
		It("returns string value", func() {
			Expect(spec.StatusApproved.String()).To(Equal("approved"))
			Expect(spec.StatusCompleted.String()).To(Equal("completed"))
		})
	})

	Describe("Validate", func() {
		It("accepts valid status", func() {
			Expect(spec.StatusApproved.Validate(ctx)).To(Succeed())
		})
		It("rejects unknown status", func() {
			Expect(spec.Status("bogus").Validate(ctx)).To(MatchError(ContainSubstring("invalid")))
		})
	})

	Describe("CanTransitionTo", func() {
		It("allows valid forward transitions", func() {
			Expect(spec.StatusIdea.CanTransitionTo(ctx, spec.StatusDraft)).To(Succeed())
			Expect(spec.StatusDraft.CanTransitionTo(ctx, spec.StatusApproved)).To(Succeed())
			Expect(spec.StatusApproved.CanTransitionTo(ctx, spec.StatusGenerating)).To(Succeed())
			Expect(spec.StatusGenerating.CanTransitionTo(ctx, spec.StatusPrompted)).To(Succeed())
			Expect(spec.StatusPrompted.CanTransitionTo(ctx, spec.StatusVerifying)).To(Succeed())
			Expect(spec.StatusVerifying.CanTransitionTo(ctx, spec.StatusCompleted)).To(Succeed())
		})
		It("allows unapprove edge: approved → draft", func() {
			Expect(spec.StatusApproved.CanTransitionTo(ctx, spec.StatusDraft)).To(Succeed())
		})
		It("rejects invalid transition", func() {
			err := spec.StatusDraft.CanTransitionTo(ctx, spec.StatusCompleted)
			Expect(err).To(HaveOccurred())
			Expect(err).To(MatchError(ContainSubstring("draft")))
			Expect(err).To(MatchError(ContainSubstring("completed")))
		})
		It("rejects idea → completed", func() {
			Expect(spec.StatusIdea.CanTransitionTo(ctx, spec.StatusCompleted)).To(HaveOccurred())
		})
	})

	Describe("IsTerminal", func() {
		It("returns true for completed", func() {
			Expect(spec.StatusCompleted.IsTerminal()).To(BeTrue())
		})
		It("returns false for non-terminal statuses", func() {
			Expect(spec.StatusVerifying.IsTerminal()).To(BeFalse())
			Expect(spec.StatusApproved.IsTerminal()).To(BeFalse())
		})
	})

	Describe("IsPreExecution", func() {
		It("returns true for pre-execution statuses", func() {
			Expect(spec.StatusIdea.IsPreExecution()).To(BeTrue())
			Expect(spec.StatusDraft.IsPreExecution()).To(BeTrue())
			Expect(spec.StatusApproved.IsPreExecution()).To(BeTrue())
			Expect(spec.StatusGenerating.IsPreExecution()).To(BeTrue())
		})
		It("returns false for active and terminal statuses", func() {
			Expect(spec.StatusPrompted.IsPreExecution()).To(BeFalse())
			Expect(spec.StatusCompleted.IsPreExecution()).To(BeFalse())
		})
	})

	Describe("IsActive", func() {
		It("returns true for active statuses", func() {
			Expect(spec.StatusPrompted.IsActive()).To(BeTrue())
			Expect(spec.StatusVerifying.IsActive()).To(BeTrue())
		})
		It("returns false for pre-execution and terminal statuses", func() {
			Expect(spec.StatusApproved.IsActive()).To(BeFalse())
			Expect(spec.StatusCompleted.IsActive()).To(BeFalse())
		})
	})

	Describe("Load permissiveness", func() {
		var dir string

		BeforeEach(func() {
			var err error
			dir, err = os.MkdirTemp("", "spec-lifecycle-*")
			Expect(err).NotTo(HaveOccurred())
		})

		AfterEach(func() {
			_ = os.RemoveAll(dir)
		})

		It("accepts legacy queued status without error", func() {
			path := filepath.Join(dir, "001-legacy.md")
			Expect(
				os.WriteFile(path, []byte("---\nstatus: queued\n---\n# Spec\n"), 0600),
			).To(Succeed())
			sf, err := spec.Load(ctx, path, libtime.NewCurrentDateTime())
			Expect(err).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal("queued"))
		})

		It("accepts valid status string", func() {
			path := filepath.Join(dir, "002-valid.md")
			Expect(
				os.WriteFile(path, []byte("---\nstatus: approved\n---\n# Spec\n"), 0600),
			).To(Succeed())
			sf, err := spec.Load(ctx, path, libtime.NewCurrentDateTime())
			Expect(err).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal("approved"))
		})

		It("accepts file with no frontmatter", func() {
			path := filepath.Join(dir, "003-no-fm.md")
			Expect(
				os.WriteFile(path, []byte("# No frontmatter\n\nJust content.\n"), 0600),
			).To(Succeed())
			sf, err := spec.Load(ctx, path, libtime.NewCurrentDateTime())
			Expect(err).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal(""))
		})
	})
})

var _ = Describe("rejected status", func() {
	var ctx context.Context
	var dir string

	BeforeEach(func() {
		ctx = context.Background()
		var err error
		dir, err = os.MkdirTemp("", "spec-rejected-*")
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		_ = os.RemoveAll(dir)
	})

	It("StatusRejected is in AvailableSpecStatuses", func() {
		Expect(spec.AvailableSpecStatuses.Contains(spec.StatusRejected)).To(BeTrue())
	})

	Describe("IsRejectable returns true from rejectable states", func() {
		It("returns true for idea", func() {
			Expect(spec.StatusIdea.IsRejectable()).To(BeTrue())
		})
		It("returns true for draft", func() {
			Expect(spec.StatusDraft.IsRejectable()).To(BeTrue())
		})
		It("returns true for approved", func() {
			Expect(spec.StatusApproved.IsRejectable()).To(BeTrue())
		})
		It("returns true for generating", func() {
			Expect(spec.StatusGenerating.IsRejectable()).To(BeTrue())
		})
		It("returns true for prompted", func() {
			Expect(spec.StatusPrompted.IsRejectable()).To(BeTrue())
		})
	})

	Describe("IsRejectable returns false from non-rejectable states", func() {
		It("returns false for verifying", func() {
			Expect(spec.StatusVerifying.IsRejectable()).To(BeFalse())
		})
		It("returns false for completed", func() {
			Expect(spec.StatusCompleted.IsRejectable()).To(BeFalse())
		})
		It("returns false for rejected", func() {
			Expect(spec.StatusRejected.IsRejectable()).To(BeFalse())
		})
	})

	Describe("valid reject transitions succeed", func() {
		It("idea → rejected", func() {
			Expect(spec.StatusIdea.CanTransitionTo(ctx, spec.StatusRejected)).To(Succeed())
		})
		It("draft → rejected", func() {
			Expect(spec.StatusDraft.CanTransitionTo(ctx, spec.StatusRejected)).To(Succeed())
		})
		It("approved → rejected", func() {
			Expect(spec.StatusApproved.CanTransitionTo(ctx, spec.StatusRejected)).To(Succeed())
		})
		It("generating → rejected", func() {
			Expect(spec.StatusGenerating.CanTransitionTo(ctx, spec.StatusRejected)).To(Succeed())
		})
		It("prompted → rejected", func() {
			Expect(spec.StatusPrompted.CanTransitionTo(ctx, spec.StatusRejected)).To(Succeed())
		})
	})

	Describe("no outgoing edges from rejected and non-pre-execution cannot be rejected", func() {
		It("rejected cannot transition to draft", func() {
			Expect(spec.StatusRejected.CanTransitionTo(ctx, spec.StatusDraft)).To(HaveOccurred())
		})
		It("verifying cannot transition to rejected", func() {
			Expect(
				spec.StatusVerifying.CanTransitionTo(ctx, spec.StatusRejected),
			).To(HaveOccurred())
		})
		It("completed cannot transition to rejected", func() {
			Expect(
				spec.StatusCompleted.CanTransitionTo(ctx, spec.StatusRejected),
			).To(HaveOccurred())
		})
	})

	Describe("StampRejected sets all three fields", func() {
		It("sets status, reason, and timestamp", func() {
			path := filepath.Join(dir, "001-spec.md")
			writeSpec(path, "draft")
			sf, err := spec.Load(ctx, path, libtime.NewCurrentDateTime())
			Expect(err).NotTo(HaveOccurred())

			sf.StampRejected("manual smoke")

			Expect(sf.Frontmatter.Status).To(Equal(string(spec.StatusRejected)))
			Expect(sf.Frontmatter.RejectedReason).To(Equal("manual smoke"))
			Expect(sf.Frontmatter.Rejected).NotTo(BeEmpty())
		})
	})
})

var _ = Describe("AutoBranchName", func() {
	DescribeTable("generates canonical branch names",
		func(input, expected string) {
			Expect(spec.AutoBranchName(input)).To(Equal(expected))
		},
		Entry("spec with 3-digit prefix", "028-shared-branch-per-spec", "dark-factory/spec-028"),
		Entry("spec with 001 prefix", "001-my-feature", "dark-factory/spec-001"),
		Entry("spec with no number", "no-number", "dark-factory/no-number"),
	)
})

var _ = Describe("ValidateBranchName", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = context.Background()
	})

	DescribeTable("validates branch names",
		func(branch string, expectErr bool) {
			err := spec.ValidateBranchName(ctx, branch)
			if expectErr {
				Expect(err).To(HaveOccurred())
			} else {
				Expect(err).NotTo(HaveOccurred())
			}
		},
		Entry("empty string is valid", "", false),
		Entry("valid spec branch", "dark-factory/spec-028", false),
		Entry("valid feature branch", "feature/my-thing", false),
		Entry("contains double dot", "../../etc", true),
		Entry("leading dash", "-bad-start", true),
		Entry("contains space", "has space", true),
		Entry("shell metachar dollar", "shell$var", true),
	)
})

var _ = Describe("AutoCompleter", func() {
	var (
		ctx          context.Context
		queueDir     string
		completedDir string
		specsDir     string
		ac           spec.AutoCompleter
	)

	BeforeEach(func() {
		ctx = context.Background()

		var err error
		queueDir, err = os.MkdirTemp("", "spec-test-queue-*")
		Expect(err).NotTo(HaveOccurred())

		completedDir, err = os.MkdirTemp("", "spec-test-completed-*")
		Expect(err).NotTo(HaveOccurred())

		specsDir, err = os.MkdirTemp("", "spec-test-specs-*")
		Expect(err).NotTo(HaveOccurred())

		pm := prompt.NewManager("", "", "", "", nil, libtime.NewCurrentDateTime())
		ac = spec.NewAutoCompleter(
			queueDir,
			completedDir,
			specsDir,
			specsDir,
			specsDir,
			libtime.NewCurrentDateTime(),
			"",
			notifier.NewMultiNotifier(),
			pm,
		)
	})

	AfterEach(func() {
		_ = os.RemoveAll(queueDir)
		_ = os.RemoveAll(completedDir)
		_ = os.RemoveAll(specsDir)
	})

	Context("when specID is empty", func() {
		It("does nothing and reports no transition", func() {
			transitioned, err := ac.CheckAndComplete(ctx, "")
			Expect(err).NotTo(HaveOccurred())
			Expect(transitioned).To(BeFalse())
		})
	})

	Context("when no prompt links the spec", func() {
		It("reports no transition and leaves the spec in prompted", func() {
			writeSpec(filepath.Join(specsDir, "stranded-spec.md"), "prompted")

			transitioned, err := ac.CheckAndComplete(ctx, "stranded-spec")
			Expect(err).NotTo(HaveOccurred())
			Expect(transitioned).To(BeFalse())

			sf, loadErr := spec.Load(
				ctx,
				filepath.Join(specsDir, "stranded-spec.md"),
				libtime.NewCurrentDateTime(),
			)
			Expect(loadErr).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal("prompted"))
		})
	})

	Context("when all linked prompts are completed", func() {
		It("marks the spec as verifying", func() {
			// Two completed prompts referencing spec-001
			writePrompt(filepath.Join(completedDir, "001-first.md"), "completed", "spec-001")
			writePrompt(filepath.Join(completedDir, "002-second.md"), "completed", "spec-001")

			// Create spec file with status queued
			writeSpec(filepath.Join(specsDir, "spec-001.md"), "queued")

			transitioned, err := ac.CheckAndComplete(ctx, "spec-001")
			Expect(err).NotTo(HaveOccurred())
			Expect(transitioned).To(BeTrue())

			// Verify spec file is now verifying
			sf, loadErr := spec.Load(
				ctx,
				filepath.Join(specsDir, "spec-001.md"),
				libtime.NewCurrentDateTime(),
			)
			Expect(loadErr).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal("verifying"))
		})

		It("fires spec_verifying notification when transitioning to verifying", func() {
			fakeNotifier := &mocks.Notifier{}

			pm := prompt.NewManager("", "", "", "", nil, libtime.NewCurrentDateTime())
			acWithNotifier := spec.NewAutoCompleter(
				queueDir,
				completedDir,
				specsDir,
				specsDir,
				specsDir,
				libtime.NewCurrentDateTime(),
				"test-project",
				fakeNotifier,
				pm,
			)

			writePrompt(filepath.Join(completedDir, "001-first.md"), "completed", "spec-notify")
			writeSpec(filepath.Join(specsDir, "spec-notify.md"), "queued")

			_, err := acWithNotifier.CheckAndComplete(ctx, "spec-notify")
			Expect(err).NotTo(HaveOccurred())

			Expect(fakeNotifier.NotifyCallCount()).To(Equal(1))
			_, event := fakeNotifier.NotifyArgsForCall(0)
			Expect(event.EventType).To(Equal("spec_verifying"))
			Expect(event.ProjectName).To(Equal("test-project"))
		})
	})

	Context("when some linked prompts are still in queue", func() {
		It("does NOT mark the spec as completed", func() {
			// One completed, one still queued
			writePrompt(filepath.Join(completedDir, "001-first.md"), "completed", "spec-002")
			writePrompt(filepath.Join(queueDir, "002-second.md"), "queued", "spec-002")

			// Create spec file with status queued
			writeSpec(filepath.Join(specsDir, "spec-002.md"), "queued")

			transitioned, err := ac.CheckAndComplete(ctx, "spec-002")
			Expect(err).NotTo(HaveOccurred())
			Expect(transitioned).To(BeFalse())

			// Verify spec file is still queued
			sf, loadErr := spec.Load(
				ctx,
				filepath.Join(specsDir, "spec-002.md"),
				libtime.NewCurrentDateTime(),
			)
			Expect(loadErr).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal("queued"))
		})
	})

	Context("when spec is already completed", func() {
		It("is a no-op", func() {
			writePrompt(filepath.Join(completedDir, "001-first.md"), "completed", "spec-003")

			// Create spec file already completed
			writeSpec(filepath.Join(specsDir, "spec-003.md"), "completed")

			_, err := ac.CheckAndComplete(ctx, "spec-003")
			Expect(err).NotTo(HaveOccurred())

			// Status unchanged
			sf, loadErr := spec.Load(
				ctx,
				filepath.Join(specsDir, "spec-003.md"),
				libtime.NewCurrentDateTime(),
			)
			Expect(loadErr).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal("completed"))
		})
	})

	Context("when spec is already verifying", func() {
		It("is a no-op", func() {
			writePrompt(filepath.Join(completedDir, "001-first.md"), "completed", "spec-009")

			// Create spec file already in verifying state
			writeSpec(filepath.Join(specsDir, "spec-009.md"), "verifying")

			_, err := ac.CheckAndComplete(ctx, "spec-009")
			Expect(err).NotTo(HaveOccurred())

			// Status unchanged
			sf, loadErr := spec.Load(
				ctx,
				filepath.Join(specsDir, "spec-009.md"),
				libtime.NewCurrentDateTime(),
			)
			Expect(loadErr).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal("verifying"))
		})
	})

	Context("when no prompts reference the spec", func() {
		It("does nothing", func() {
			// No prompts link to spec-004
			writeSpec(filepath.Join(specsDir, "spec-004.md"), "queued")

			_, err := ac.CheckAndComplete(ctx, "spec-004")
			Expect(err).NotTo(HaveOccurred())

			// Status unchanged
			sf, loadErr := spec.Load(
				ctx,
				filepath.Join(specsDir, "spec-004.md"),
				libtime.NewCurrentDateTime(),
			)
			Expect(loadErr).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal("queued"))
		})
	})

	Context("when prompts use multi-spec array", func() {
		It("counts prompts that include the spec in their array", func() {
			// Prompt belongs to both spec-005 and spec-006 — completed
			fm := "---\nstatus: completed\nspec: [\"spec-005\", \"spec-006\"]\n---\n# Test\n\nContent.\n"
			Expect(
				os.WriteFile(filepath.Join(completedDir, "001-multi.md"), []byte(fm), 0600),
			).To(Succeed())

			writeSpec(filepath.Join(specsDir, "spec-005.md"), "queued")

			_, err := ac.CheckAndComplete(ctx, "spec-005")
			Expect(err).NotTo(HaveOccurred())

			sf, loadErr := spec.Load(
				ctx,
				filepath.Join(specsDir, "spec-005.md"),
				libtime.NewCurrentDateTime(),
			)
			Expect(loadErr).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal("verifying"))
		})

		It("does not complete spec when one of multiple prompts is still queued", func() {
			// Prompt 1: completed, references spec-007
			writePrompt(filepath.Join(completedDir, "001-done.md"), "completed", "spec-007")
			// Prompt 2: queued, multi-spec including spec-007
			fm := "---\nstatus: queued\nspec: [\"spec-007\", \"spec-008\"]\n---\n# Test\n\nContent.\n"
			Expect(
				os.WriteFile(filepath.Join(queueDir, "002-multi.md"), []byte(fm), 0600),
			).To(Succeed())

			writeSpec(filepath.Join(specsDir, "spec-007.md"), "queued")

			_, err := ac.CheckAndComplete(ctx, "spec-007")
			Expect(err).NotTo(HaveOccurred())

			sf, loadErr := spec.Load(
				ctx,
				filepath.Join(specsDir, "spec-007.md"),
				libtime.NewCurrentDateTime(),
			)
			Expect(loadErr).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal("queued"))
		})
	})

	Context("with numeric spec IDs and descriptive file names", func() {
		It("marks spec verifying when specID '019' matches file '019-review-fix-loop.md'", func() {
			// Prompts store spec: ["019"] — the short numeric form
			writePrompt(filepath.Join(completedDir, "100-first.md"), "completed", "019")
			writePrompt(filepath.Join(completedDir, "101-second.md"), "completed", "019")

			// Spec file has the full descriptive name
			writeSpec(filepath.Join(specsDir, "019-review-fix-loop.md"), "queued")

			_, err := ac.CheckAndComplete(ctx, "019")
			Expect(err).NotTo(HaveOccurred())

			sf, loadErr := spec.Load(
				ctx,
				filepath.Join(specsDir, "019-review-fix-loop.md"),
				libtime.NewCurrentDateTime(),
			)
			Expect(loadErr).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal("verifying"))
		})

		It("does NOT mark spec verifying when some prompts are still queued", func() {
			writePrompt(filepath.Join(completedDir, "100-done.md"), "completed", "019")
			writePrompt(filepath.Join(queueDir, "101-pending.md"), "queued", "019")

			writeSpec(filepath.Join(specsDir, "019-review-fix-loop.md"), "queued")

			_, err := ac.CheckAndComplete(ctx, "019")
			Expect(err).NotTo(HaveOccurred())

			sf, loadErr := spec.Load(
				ctx,
				filepath.Join(specsDir, "019-review-fix-loop.md"),
				libtime.NewCurrentDateTime(),
			)
			Expect(loadErr).NotTo(HaveOccurred())
			Expect(sf.Frontmatter.Status).To(Equal("queued"))
		})
	})
})
