"""Words that tell one group of texts from the others: TF-IDF where a group counts as one text."""

import math
import re
from collections import Counter
from collections.abc import Iterable

_NOT_WORDS = re.compile(r"https?://\S+|www\.\S+|\S+@\S+|@\w+|t\.me/\S+")
_WORD = re.compile(r"[^\W\d_]{3,}")

STOP_WORDS = frozenset(
    """
    без был была были было быть вам вас ведь весь вот все всего всем всех вообще где для его еще
    если есть ещё или именно как какая какие какой когда кого кому кто куда либо лучше между меня
    мне много может можно мой моя надо наш него нее ней нет нибудь никто них ничего нужно она они
    оно очень под пока после потом почему почти при про просто раз разве сам сейчас себе себя
    снова так такая такие такой там тебе тебя тем теперь тоже того только том тот три тут уже хотя
    чего чем через что чтоб чтобы чуть эта эти это этого этой этом этот вроде всё спасибо привет
    пожалуйста здравствуйте подскажите добрый день кстати короче типа ага сегодня
    and about after all also any are because been before being but can could did does doing don for
    from get had has have her here him his how into its just like more most much not now off one
    only other our out over own same she should some such than that the their them then there these
    they this those too under very was were what when where which while who why will with would you
    your thanks please hello
    algo algunos ante antes aquí así aún bien cada casi como con contra cual cuando del desde donde
    dos ella ellas ellos entre era esa ese eso esta estaba estan están estar este esto está fue
    fueron gracias hace hacer han hasta hay hola las les los más mas mis muy nada nos nosotros otra
    otro para pero por porque pues que quien qué sea ser sido sin sobre solo son sus también tan
    tanto tiene tienen todo todos una unas uno unos usted vez vos
    """.split()
)


def terms(text: str) -> list[str]:
    """Words and pairs of neighbours, without the most common ones."""
    words = _WORD.findall(_NOT_WORDS.sub(" ", text.lower()))
    kept = [word if word not in STOP_WORDS else "" for word in words]
    pairs = [f"{one} {two}" for one, two in zip(kept, kept[1:], strict=False) if one and two]
    return [word for word in kept if word] + pairs


def group_keywords(groups: list[Iterable[str]], count: int = 8) -> list[list[str]]:
    """The best terms of every group of texts, the best first."""
    # A text counts a term once, or one long repetition would name the whole topic.
    counts = [Counter(term for text in group for term in set(terms(text))) for group in groups]
    total: Counter[str] = Counter()
    for group in counts:
        total.update(group)
    average = sum(total.values()) / max(1, len(groups))
    found = []
    for group in counts:
        weights = {
            term: times * math.log(1 + average / total[term])
            for term, times in group.items()
            if times > 1
        }
        found.append(_without_repeats(sorted(weights, key=lambda t: (-weights[t], t)), count))
    return found


def _without_repeats(ranked: list[str], count: int) -> list[str]:
    """Drops a word that a chosen pair already has, and a pair of chosen words."""
    chosen: list[str] = []
    seen: set[str] = set()
    for term in ranked:
        words = set(term.split())
        if not words <= seen:
            chosen.append(term)
            seen |= words
        if len(chosen) == count:
            break
    return chosen
