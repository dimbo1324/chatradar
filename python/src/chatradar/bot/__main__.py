from chatradar.bot.app import main
from chatradar.bot.settings import BotSettings
from chatradar.common.service import run_service

if __name__ == "__main__":
    run_service("bot", BotSettings, main)
