// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package prompt_test

import (
	"context"

	"github.com/bborbe/errors"
	libtime "github.com/bborbe/time"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/bborbe/dark-factory/pkg/prompt"
)

var _ = Describe("PromptFile.PRBody", func() {
	newPF := func(fm prompt.Frontmatter) *prompt.PromptFile {
		return prompt.NewPromptFile("001-x.md", fm, []byte("body"), libtime.NewCurrentDateTime())
	}

	It("returns only the marker when nothing is set", func() {
		pf := newPF(prompt.Frontmatter{})
		Expect(pf.PRBody()).To(Equal("Automated by dark-factory"))
	})

	It("emits the Task line when a valid task identifier is set", func() {
		pf := newPF(prompt.Frontmatter{Task: "b38997a4-7cee-48a3-8646-b65025da25b0"})
		Expect(pf.PRBody()).To(ContainSubstring("Task: b38997a4-7cee-48a3-8646-b65025da25b0"))
	})

	It("omits a non-UUID task value rather than emitting a false record", func() {
		pf := newPF(prompt.Frontmatter{Task: "not-a-uuid"})
		Expect(pf.PRBody()).NotTo(ContainSubstring("Task:"))
	})

	It("includes spec, issue and task lines together", func() {
		pf := newPF(prompt.Frontmatter{
			Specs: prompt.SpecList{"024-remove-stale-ignore-pass"},
			Issue: "BRO-42",
			Task:  "b38997a4-7cee-48a3-8646-b65025da25b0",
		})
		body := pf.PRBody()
		Expect(body).To(ContainSubstring("Spec: 024-remove-stale-ignore-pass"))
		Expect(body).To(ContainSubstring("Issue: BRO-42"))
		Expect(body).To(ContainSubstring("Task: b38997a4-7cee-48a3-8646-b65025da25b0"))
	})

	It("SetTaskIfEmpty preserves an existing task", func() {
		pf := newPF(prompt.Frontmatter{Task: "existing"})
		pf.SetTaskIfEmpty("new")
		Expect(pf.Task()).To(Equal("existing"))
	})

	It("SetTaskIfEmpty fills an empty task", func() {
		pf := newPF(prompt.Frontmatter{})
		pf.SetTaskIfEmpty("b38997a4-7cee-48a3-8646-b65025da25b0")
		Expect(pf.Task()).To(Equal("b38997a4-7cee-48a3-8646-b65025da25b0"))
	})
})

var _ = Describe("PromptFile.ValidateTaskForPR", func() {
	newPF := func(fm prompt.Frontmatter) *prompt.PromptFile {
		return prompt.NewPromptFile(
			"prompts/001-x.md",
			fm,
			[]byte("body"),
			libtime.NewCurrentDateTime(),
		)
	}

	It("accepts a UUID task identifier", func() {
		pf := newPF(prompt.Frontmatter{Task: "b38997a4-7cee-48a3-8646-b65025da25b0"})
		Expect(pf.ValidateTaskForPR(context.Background())).To(Succeed())
	})

	It("refuses an empty task, naming the prompt path and the field", func() {
		pf := newPF(prompt.Frontmatter{})
		err := pf.ValidateTaskForPR(context.Background())
		Expect(err).To(HaveOccurred())
		Expect(errors.Is(err, prompt.ErrMissingTask)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("prompts/001-x.md"))
		Expect(err.Error()).To(ContainSubstring("task:"))
	})

	It("refuses a non-UUID task, because PRBody would omit the line", func() {
		pf := newPF(prompt.Frontmatter{Task: "not-a-uuid"})
		err := pf.ValidateTaskForPR(context.Background())
		Expect(err).To(HaveOccurred())
		Expect(errors.Is(err, prompt.ErrMissingTask)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("not-a-uuid"))
	})
})
