// The checks of the Go module: golangci-lint, the tests under the race detector, known
// vulnerabilities and the licences of the dependencies.

package xtask

import "errors"

const (
	linter              = "golangci-lint"
	testRunner          = "gotestsum"
	vulnerabilityFinder = "govulncheck"
	licenceChecker      = "go-licenses"

	// ownModule is not a dependency, so its licence is not checked.
	ownModule = "homedeck-server"

	everyPackage = "./..."

	// integrationTag marks the tests that start containers.
	integrationTag = "integration"

	// testTimeout bounds the tests of one package: containers under the race detector are slow.
	testTimeout = "20m"

	// goTestReport is the JUnit report of the Go tests.
	goTestReport = "out/test-results/go/junit.xml"

	// allowedLicences are the permissive licences of the policy, the ones homedeck allows too.
	// A copyleft dependency needs the owner's decision in internal/docs/open-questions.md.
	allowedLicences = "Apache-2.0,BSD-2-Clause,BSD-3-Clause,ISC,MIT,Unicode-3.0,Zlib"
)

func runLint(space *workspace, _ []string) error {
	return errors.Join(lintGo(space), withoutSkip(lintPython(space)))
}

func runTests(space *workspace, options []string) error {
	wanted := depthOf(options)

	return errors.Join(testGo(space, wanted), withoutSkip(testPython(space, wanted)))
}

// withoutSkip turns a skipped part into success for the commands that print no summary: the warning
// has already named it.
func withoutSkip(err error) error {
	if errors.Is(err, errSkipped) {
		return nil
	}

	return err
}

func lintGo(space *workspace) error {
	return space.run(invocation{
		program: linter, arguments: []string{"run", "--build-tags", integrationTag, everyPackage},
	})
}

// testGo runs every test afresh, none taken from the cache, with the race detector.
func testGo(space *workspace, wanted depth) error {
	arguments := []string{
		"--junitfile", space.path(goTestReport), "--",
		"-race", "-count=1", "-timeout=" + testTimeout,
	}
	if wanted.docker {
		arguments = append(arguments, "-tags="+integrationTag)
	}
	if err := space.writeFile(goTestReport, nil); err != nil {
		return err
	}

	return space.run(invocation{program: testRunner, arguments: append(arguments, everyPackage)})
}

func runDeny(space *workspace, _ []string) error {
	return space.runAll([]invocation{
		// -test: the dependencies of the tests are searched too.
		{program: vulnerabilityFinder, arguments: []string{"-test", "-tags=" + integrationTag, everyPackage}},
		{
			program: licenceChecker,
			arguments: []string{
				"check", everyPackage, "--include_tests", "--ignore", ownModule,
				"--allowed_licenses=" + allowedLicences,
			},
			environment: []string{"GOFLAGS=-tags=" + integrationTag},
		},
	})
}
