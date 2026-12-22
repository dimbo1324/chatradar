from chatradar.collector.app import main
from chatradar.collector.settings import CollectorSettings
from chatradar.common.service import run_service

if __name__ == "__main__":
    run_service("collector", CollectorSettings, main)
