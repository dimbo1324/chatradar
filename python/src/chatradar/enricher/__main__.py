from chatradar.common.service import run_service
from chatradar.enricher.app import main
from chatradar.enricher.settings import EnricherSettings

if __name__ == "__main__":
    run_service("enricher", EnricherSettings, main)
