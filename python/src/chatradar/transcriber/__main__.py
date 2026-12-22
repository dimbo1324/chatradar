from chatradar.common.service import run_service
from chatradar.transcriber.app import main
from chatradar.transcriber.settings import TranscriberSettings

if __name__ == "__main__":
    run_service("transcriber", TranscriberSettings, main)
