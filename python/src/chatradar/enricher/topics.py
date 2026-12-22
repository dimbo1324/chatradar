"""Clusters of the messages of a period."""

from typing import Any

from chatradar.enricher.database import Cluster, Key
from chatradar.enricher.keywords import group_keywords

# Fewer messages than this have no topics.
MIN_MESSAGES = 20
REDUCED = 50


def cluster_size(messages: int) -> int:
    """The least size of a topic grows with the period, slower than the number of messages."""
    return max(4, round(messages**0.5 / 4))


def build(keys: list[Key], texts: list[str], vectors: Any) -> list[Cluster]:
    """Blocks for a minute or so on ten thousand messages. The vectors are normalised."""
    import numpy as np
    from sklearn.cluster import HDBSCAN
    from sklearn.decomposition import PCA

    if len(keys) < MIN_MESSAGES:
        return []
    # In 1024 dimensions everything is equally far from everything.
    reduced = PCA(n_components=min(REDUCED, len(keys) - 1), random_state=0).fit_transform(vectors)
    reduced /= np.linalg.norm(reduced, axis=1, keepdims=True) + 1e-9
    size = cluster_size(len(keys))
    clusterer = HDBSCAN(min_cluster_size=size, min_samples=min(size, 5), copy=True)
    labels = clusterer.fit_predict(reduced)
    # -1 is noise: messages of no topic.
    groups = [np.flatnonzero(labels == label) for label in range(labels.max() + 1)]
    words = group_keywords([[texts[index] for index in group] for group in groups])
    clusters = []
    for group, keywords in zip(groups, words, strict=True):
        if not keywords:
            continue
        centre = vectors[group].mean(axis=0)
        near = vectors[group] @ (centre / (np.linalg.norm(centre) + 1e-9))
        members = {keys[index]: float(value) for index, value in zip(group, near, strict=True)}
        clusters.append(Cluster(", ".join(keywords[:3]), keywords, members))
    return clusters
