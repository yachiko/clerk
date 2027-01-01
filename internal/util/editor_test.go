package util

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/yachiko/clerk/internal/testutil"
)

var _ = Describe("Editor", func() {
	Describe("NewEditor", func() {
		It("stores the supplied config", func() {
			e := NewEditor(EditorConfig{PreferredEditor: "nvim"})
			Expect(e).NotTo(BeNil())
			Expect(e.config.PreferredEditor).To(Equal("nvim"))
		})
	})

	Describe("getEditor preference order", func() {
		BeforeEach(func() {
			// Start every test from a known empty state.
			_ = os.Unsetenv("EDITOR")
			_ = os.Unsetenv("VISUAL")
		})

		It("uses PreferredEditor when set, even if EDITOR/VISUAL exist", func() {
			testutil.SetEnv(GinkgoT(), "EDITOR", "vim")
			testutil.SetEnv(GinkgoT(), "VISUAL", "code")
			e := NewEditor(EditorConfig{PreferredEditor: "nano"})
			Expect(e.getEditor()).To(Equal("nano"))
		})

		It("falls back to EDITOR when PreferredEditor is empty", func() {
			testutil.SetEnv(GinkgoT(), "EDITOR", "vim")
			_ = os.Unsetenv("VISUAL")
			e := NewEditor(EditorConfig{})
			Expect(e.getEditor()).To(Equal("vim"))
		})

		It("falls back to VISUAL when EDITOR is unset", func() {
			_ = os.Unsetenv("EDITOR")
			testutil.SetEnv(GinkgoT(), "VISUAL", "code --wait")
			e := NewEditor(EditorConfig{})
			Expect(e.getEditor()).To(Equal("code --wait"))
		})
	})

	Describe("createSecureTempFile + secureDelete", func() {
		It("creates a 0600 file and removes it on secureDelete", func() {
			tmp := testutil.TempDir(GinkgoT())
			e := NewEditor(EditorConfig{TempDir: tmp})

			path, err := e.createSecureTempFile("hello world", ".txt")
			Expect(err).NotTo(HaveOccurred())
			Expect(path).To(BeAnExistingFile())

			info, err := os.Stat(path)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode().Perm()).To(Equal(os.FileMode(0600)))

			Expect(e.secureDelete(path)).To(Succeed())
			_, err = os.Stat(path)
			Expect(os.IsNotExist(err)).To(BeTrue())
		})
	})

	Describe("default temp directory", func() {
		var home, runtimeDir string

		prepare := func() string {
			GinkgoHelper()
			session, err := NewEditor(EditorConfig{PreferredEditor: "true"}).Prepare("secret", ".txt")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { _ = session.Close() })
			return session.path
		}
		expectPrivate := func(dir string) {
			GinkgoHelper()
			info, err := os.Lstat(dir)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.IsDir()).To(BeTrue())
			if runtime.GOOS != "windows" {
				Expect(info.Mode().Perm()).To(Equal(os.FileMode(0700)))
			}
		}

		BeforeEach(func() {
			home = testutil.IsolateHome(GinkgoT())
			testutil.SetEnv(GinkgoT(), "USERPROFILE", home)
			runtimeDir = testutil.TempDir(GinkgoT())
			testutil.SetEnv(GinkgoT(), "XDG_RUNTIME_DIR", runtimeDir)
			tempDir := testutil.TempDir(GinkgoT())
			testutil.SetEnv(GinkgoT(), "TMPDIR", tempDir)
			testutil.SetEnv(GinkgoT(), "TMP", tempDir)
		})

		It("uses a private directory under XDG_RUNTIME_DIR", func() {
			path := prepare()
			Expect(filepath.Dir(path)).To(Equal(filepath.Join(runtimeDir, "clerk")))
			expectPrivate(filepath.Dir(path))
		})

		DescribeTable("uses ~/.clerk/tmp without a usable XDG_RUNTIME_DIR",
			func(value func() string) {
				testutil.SetEnv(GinkgoT(), "XDG_RUNTIME_DIR", value())
				path := prepare()
				Expect(filepath.Dir(path)).To(Equal(filepath.Join(home, ".clerk", "tmp")))
				expectPrivate(filepath.Dir(path))
			},
			Entry("unset", func() string { return "" }),
			Entry("missing", func() string { return filepath.Join(runtimeDir, "missing") }),
			Entry("a file", func() string { return testutil.TempFile(GinkgoT(), runtimeDir, "file", "") }),
			Entry("relative", func() string { return "." }),
		)

		It("tightens an existing directory that others can access", func() {
			if runtime.GOOS == "windows" {
				Skip("permission bits do not apply")
			}
			dir := filepath.Join(runtimeDir, "clerk")
			Expect(os.Mkdir(dir, 0700)).To(Succeed())
			Expect(os.Chmod(dir, 0755)).To(Succeed())
			Expect(filepath.Dir(prepare())).To(Equal(dir))
			expectPrivate(dir)
		})

		It("never writes through a symlinked directory", func() {
			if runtime.GOOS == "windows" {
				Skip("creating symlinks needs extra privileges")
			}
			target := testutil.TempDir(GinkgoT())
			Expect(os.Symlink(target, filepath.Join(runtimeDir, "clerk"))).To(Succeed())
			Expect(filepath.Dir(prepare())).To(Equal(filepath.Join(home, ".clerk", "tmp")))

			fallback := filepath.Join(home, ".clerk", "tmp")
			Expect(os.RemoveAll(fallback)).To(Succeed())
			Expect(os.Symlink(target, fallback)).To(Succeed())
			_, err := NewEditor(EditorConfig{PreferredEditor: "true"}).Prepare("secret", ".txt")
			Expect(err).To(MatchError(ContainSubstring("not a directory")))
			Expect(os.ReadDir(target)).To(BeEmpty())
		})

		Describe("leftovers", func() {
			const buffer = "clerk-0123456789abcdef0123456789abcdef.txt"
			var dir, oldTempDir string

			age := func(path string, d time.Duration) string {
				GinkgoHelper()
				testutil.TempFile(GinkgoT(), filepath.Dir(path), filepath.Base(path), "secret")
				Expect(os.Chtimes(path, time.Now().Add(-d), time.Now().Add(-d))).To(Succeed())
				return path
			}

			BeforeEach(func() {
				dir = filepath.Join(runtimeDir, "clerk")
				Expect(os.Mkdir(dir, 0700)).To(Succeed())
				oldTempDir = os.TempDir()
			})

			DescribeTable("removes old files that belong to an edit buffer",
				func(name string) {
					path := age(filepath.Join(dir, name), 25*time.Hour)
					current := prepare()
					Expect(path).NotTo(BeAnExistingFile())
					Expect(current).To(BeAnExistingFile())
				},
				Entry("buffer", buffer),
				Entry("vim swap file", "."+buffer+".swp"),
				Entry("second vim swap file", "."+buffer+".swo"),
				Entry("vim undo file", "."+buffer+".un~"),
				Entry("backup", buffer+"~"),
				Entry("nano emergency save", buffer+".save"),
				Entry("emacs auto-save", "#"+buffer+"#"),
			)

			DescribeTable("keeps files that do not",
				func(name string) {
					path := age(filepath.Join(dir, name), 25*time.Hour)
					prepare()
					Expect(path).To(BeAnExistingFile())
				},
				Entry("unrelated", "other.txt"),
				Entry("unrelated swap file", ".other.txt.swp"),
				Entry("short random part", "clerk-0123.txt"),
				Entry("random part that is not hex", "clerk-0123456789abcdef0123456789abcdeg.txt"),
				Entry("other suffix", buffer+".orig.txt"),
				Entry("other prefix", "my-"+buffer),
			)

			It("keeps recent files, which may be in use", func() {
				recent := age(filepath.Join(dir, buffer), 23*time.Hour)
				swap := age(filepath.Join(dir, "."+buffer+".swp"), 23*time.Hour)
				prepare()
				Expect(recent).To(BeAnExistingFile())
				Expect(swap).To(BeAnExistingFile())
			})

			It("removes old buffers from the location earlier versions used", func() {
				old := age(filepath.Join(oldTempDir, buffer), 25*time.Hour)
				recent := age(filepath.Join(oldTempDir, "clerk-ffffffffffffffffffffffffffffffff.txt"), 23*time.Hour)
				other := age(filepath.Join(oldTempDir, "clerk-notes.txt"), 25*time.Hour)
				sideFile := age(filepath.Join(oldTempDir, buffer+"~"), 25*time.Hour)
				prepare()
				Expect(old).NotTo(BeAnExistingFile())
				Expect(recent).To(BeAnExistingFile())
				Expect(other).To(BeAnExistingFile())
				Expect(sideFile).To(BeAnExistingFile())
			})

			It("does not touch symlinks or their targets", func() {
				if runtime.GOOS == "windows" {
					Skip("creating symlinks needs extra privileges")
				}
				target := age(filepath.Join(home, "target.txt"), 25*time.Hour)
				for _, location := range []string{dir, oldTempDir} {
					Expect(os.Symlink(target, filepath.Join(location, buffer))).To(Succeed())
				}
				prepare()
				Expect(os.ReadFile(target)).To(Equal([]byte("secret")))
				for _, location := range []string{dir, oldTempDir} {
					_, err := os.Lstat(filepath.Join(location, buffer))
					Expect(err).NotTo(HaveOccurred())
				}
			})
		})

		It("leaves an explicit TempDir as it is", func() {
			dir := testutil.TempDir(GinkgoT())
			old := testutil.TempFile(GinkgoT(), dir, "clerk-0123456789abcdef0123456789abcdef.txt", "")
			Expect(os.Chtimes(old, time.Now().Add(-48*time.Hour), time.Now().Add(-48*time.Hour))).To(Succeed())
			session, err := NewEditor(EditorConfig{PreferredEditor: "true", TempDir: dir}).Prepare("secret", ".txt")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { _ = session.Close() })
			Expect(filepath.Dir(session.path)).To(Equal(dir))
			Expect(old).To(BeAnExistingFile())
		})
	})

	Describe("Edit (round-trip with a no-op editor)", func() {
		// Use PATH lookup rather than a hardcoded /bin/true so the test runs on
		// any unix-y system that ships a `true` binary somewhere on PATH.
		It("returns the original content when the editor exits 0 without writing", func() {
			if runtime.GOOS == "windows" {
				Skip("relies on a unix 'true' binary on PATH")
			}
			truePath, err := exec.LookPath("true")
			if err != nil {
				Skip("no 'true' binary on PATH")
			}

			tmp := testutil.TempDir(GinkgoT())
			e := NewEditor(EditorConfig{PreferredEditor: truePath, TempDir: tmp})

			got, err := e.Edit("payload", ".txt")
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal("payload"))
		})
	})

	Describe("GetEditorName", func() {
		BeforeEach(func() {
			_ = os.Unsetenv("EDITOR")
			_ = os.Unsetenv("VISUAL")
		})

		It("strips path components and command-line args", func() {
			e := NewEditor(EditorConfig{PreferredEditor: "/usr/bin/nvim --headless"})
			Expect(e.GetEditorName()).To(Equal("nvim"))
		})

		It("reports 'none' when no editor is configured and PATH yields nothing", func() {
			if runtime.GOOS != "linux" {
				Skip("linux-only: fallback logic looks up nano/vi on PATH")
			}
			testutil.SetEnv(GinkgoT(), "PATH", "")
			e := NewEditor(EditorConfig{})
			Expect(e.GetEditorName()).To(Equal("none"))
		})
	})
})
