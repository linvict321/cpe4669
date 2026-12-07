import json
import os
import re
import socket
from collections import Counter

import redis

db = redis.Redis.from_url(
    os.environ["REDIS_URL"],
    decode_responses=True,
)


def count_words(text):
    words = re.findall(r"\b\w+\b", text.lower())
    return dict(Counter(words))


def main():
    worker_id = socket.gethostname()
    print(f"Worker {worker_id} waiting for jobs", flush=True)

    while True:
        _, payload = db.blpop("wordcount:jobs", timeout=0)
        job = json.loads(payload)

        counts = count_words(job["text"])

        result = {
            "id": job["id"],
            "status": "completed",
            "worker": worker_id,
            "total_words": sum(counts.values()),
            "counts": counts,
        }

        db.set(f"result:{job['id']}", json.dumps(result))
        print(f"Worker {worker_id} completed {job['id']}", flush=True)


if __name__ == "__main__":
    main()