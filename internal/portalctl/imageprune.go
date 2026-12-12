package portalctl

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"
	"text/tabwriter"

	"exam-platform/internal/imagecheck"
	"exam-platform/internal/storage"
)

// KnownImages reads which exams there are and which build of each is the current one (storage.KnownExamImages).
type KnownImages func(ctx context.Context, database string) (storage.KnownImages, error)

var (
	examImagePattern    = regexp.MustCompile(`^localhost/cbe-exam/([a-z0-9][a-z0-9_-]{0,63}):([0-9a-f]{16})$`)
	pendingImagePattern = regexp.MustCompile(`^localhost/cbe-pending/`)
)

// A candidate is an image `image prune` would remove, and why.
type candidate struct {
	ref, id, size, why string
}

// imagePrune is `image prune`: the images the runner built that nothing wants, and the unnamed ones left by builds.
func imagePrune(args []string, env Env) int {
	fs := newFlags("image prune", env)
	yes := fs.Bool("yes", false, "do not ask before removing")
	if code, ok := noOperands(fs, args, env); !ok {
		return code
	}
	c, err := serverForImages(env)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	podman, err := runnerPodman(env, c.L)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return 1
	}
	read := env.KnownImages
	if read == nil {
		read = storage.KnownExamImages
	}
	known, err := read(context.Background(), c.L.Database)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: reading the exam server's database (%s): %v\n", c.L.Database, err)
		return 1
	}
	// A build makes images and takes them away again; what it holds at this moment is not left over.
	if known.Building {
		fmt.Fprintln(env.Stderr, "error: an image is being built, or waits to be: try again when it is done")
		return 1
	}
	found, err := listImages(podman)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: asking the container runtime for its images: %v\n", err)
		return 1
	}
	remove := unwanted(found, known)
	if len(remove) == 0 {
		fmt.Fprintln(env.Stdout, "Nothing to remove: every image is the current one of an exam, or a course image.")
		return 0
	}
	if !proceedImages(env, remove, *yes) {
		return 1
	}
	return removeImages(env, podman, remove)
}

// listImages lists the images of the runner's account, each with its name ("" for one that has none), ID and size. An image with
// several names is listed under each; one with none, once.
func listImages(podman imagecheck.Podman) ([]candidate, error) {
	var out, errs bytes.Buffer
	if err := podman(context.Background(), []string{"images", "--noheading", "--format", "{{.Repository}}:{{.Tag}}\t{{.ID}}\t{{.Size}}"}, &out, &errs); err != nil {
		return nil, fmt.Errorf("%w: %s", err, firstLine(errs.String(), ""))
	}
	var found []candidate
	unnamed := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			continue
		}
		image := candidate{ref: fields[0], id: fields[1], size: fields[2]}
		if strings.HasPrefix(image.ref, "<none>") {
			if unnamed[image.id] {
				continue
			}
			unnamed[image.id], image.ref = true, ""
		}
		found = append(found, image)
	}
	return found, nil
}

func unwanted(found []candidate, known storage.KnownImages) []candidate {
	var remove []candidate
	for _, image := range found {
		switch {
		case image.ref == "":
			image.why = "no name: left by a build or a replaced image"
		case pendingImagePattern.MatchString(image.ref):
			image.why = "left by a build that did not finish"
		default:
			match := examImagePattern.FindStringSubmatch(image.ref)
			if match == nil {
				continue // a course image, or the administrator's own: not ours to say
			}
			current, exists := known.Current[match[1]]
			switch {
			case !exists:
				image.why = "its exam was deleted"
			case current != match[2]:
				image.why = "an older build: the exam's containers are made from a newer one"
			default:
				continue
			}
		}
		remove = append(remove, image)
	}
	return remove
}

func proceedImages(env Env, remove []candidate, yes bool) bool {
	w := tabwriter.NewWriter(env.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "IMAGE\tSIZE\tWHY")
	for _, image := range remove {
		name := image.ref
		if name == "" {
			name = shortID(image.id)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", name, image.size, image.why)
	}
	w.Flush()
	if yes {
		return true
	}
	if !env.Interactive {
		fmt.Fprintln(env.Stderr, "error: there is no one to ask: add --yes to remove them")
		return false
	}
	return confirm(env, fmt.Sprintf("\nRemove %d image(s)? An image a container still uses is kept.", len(remove)))
}

// removeImages removes each image, by its name or its ID. The runtime keeps one that a container uses, and says so; the others go on.
func removeImages(env Env, podman imagecheck.Podman, remove []candidate) int {
	failed := 0
	for _, image := range remove {
		target := image.ref
		if target == "" {
			target = image.id
		}
		var out, errs bytes.Buffer
		if err := podman(context.Background(), []string{"rmi", target}, &out, &errs); err != nil {
			fmt.Fprintf(env.Stderr, "kept %s: %s\n", target, strings.TrimSpace(firstLine(errs.String(), err.Error())))
			failed++
			continue
		}
		fmt.Fprintf(env.Stdout, "removed %s\n", target)
	}
	if failed > 0 {
		fmt.Fprintf(env.Stderr, "%d image(s) were kept: the runtime says why above (usually a container uses them)\n", failed)
		return 1
	}
	return 0
}

func firstLine(text, otherwise string) string {
	if line, _, _ := strings.Cut(strings.TrimSpace(text), "\n"); line != "" {
		return line
	}
	return otherwise
}
