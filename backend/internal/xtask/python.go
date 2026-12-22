// The checks of the Python services: a uv workspace in python/ with ruff, pyright and pytest.

package xtask

import "errors"

const (
	uv           = "uv"
	pythonFolder = "python"

	// integrationSwitch turns on the Python tests that start containers.
	integrationSwitch = "HOMEDECK_INTEGRATION=1"
)

func runPython(space *workspace, options []string) error {
	wanted := depthOf(options)
	err := lintPython(space)
	if !wanted.quick {
		err = errors.Join(err, testPython(space, wanted))
	}

	return withoutSkip(err)
}

func pythonCall(arguments ...string) invocation {
	return invocation{program: uv, folder: pythonFolder, arguments: arguments}
}

// syncPython installs exactly what the lock names. It fails when the lock does not match the
// manifests, so an unlocked dependency never reaches a green gate.
func syncPython(space *workspace) error {
	if !isInstalled(uv) {
		return space.withoutTool(uv, "the Python services are not checked")
	}

	return space.run(pythonCall("sync", "--all-packages", "--locked"))
}

func lintPython(space *workspace) error {
	if err := syncPython(space); err != nil {
		return err
	}

	return space.runAll([]invocation{
		pythonCall("run", "ruff", "check"),
		pythonCall("run", "ruff", "format", "--check"),
		pythonCall("run", "pyright"),
	})
}

func testPython(space *workspace, wanted depth) error {
	if err := syncPython(space); err != nil {
		return err
	}
	call := pythonCall("run", "pytest", "-q")
	if wanted.docker {
		call.environment = []string{integrationSwitch}
	}

	return space.run(call)
}
