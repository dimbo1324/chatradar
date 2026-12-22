# The parsers run in child processes, which import this module again: they need none of the service.
if __name__ == "__main__":
    from chatradar.common.service import run_service
    from chatradar.linker.app import main
    from chatradar.linker.settings import LinkerSettings

    run_service("linker", LinkerSettings, main)
