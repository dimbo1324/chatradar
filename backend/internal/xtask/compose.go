// The deployment files: Docker Compose must accept them with the example environment, on a machine
// with an NVIDIA card and on one without.

package xtask

const (
	docker      = "docker"
	composeFile = "deploy/compose.yaml"
	gpuOverlay  = "deploy/compose.gpu.yaml"
	exampleEnv  = "deploy/.env.example"
)

func checkCompose(space *workspace) error {
	if !isInstalled(docker) {
		return space.withoutTool(docker, "the Compose files are not checked")
	}

	return space.runAll([]invocation{
		composeConfig("-f", composeFile),
		composeConfig("-f", composeFile, "-f", gpuOverlay),
	})
}

// composeConfig parses the files with every profile on, so no service escapes the check. It starts
// nothing and reads no secret. `--no-env-resolution`: the services name deploy/.env, which exists
// only on a machine that runs the stack.
func composeConfig(files ...string) invocation {
	arguments := append([]string{"compose", "--env-file", exampleEnv}, files...)

	return invocation{
		program:   docker,
		arguments: append(arguments, "--profile", "*", "config", "--no-env-resolution", "--quiet"),
	}
}
