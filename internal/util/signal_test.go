package util

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("SignalHandler", func() {
	It("runs all registered cleanups in reverse-registration order", func() {
		sh := NewSignalHandler()

		var order []int
		for i := 1; i <= 3; i++ {
			sh.RegisterCleanup(func() { order = append(order, i) })
		}
		sh.cleanup()

		Expect(order).To(Equal([]int{3, 2, 1}))
	})
})
