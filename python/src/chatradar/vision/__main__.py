# The parsers run in child processes, which import this module again: they need none of the service.
if __name__ == "__main__":
    from chatradar.common.service import run_service
    from chatradar.vision.app import main
    from chatradar.vision.settings import VisionSettings

    run_service("vision", VisionSettings, main)
