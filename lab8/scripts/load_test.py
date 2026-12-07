import json
import os
import time
import uuid

import redis


def main():
    db = redis.Redis.from_url(os.environ["REDIS_URL"])
    text = "hello world " * 50000
    deadline = time.monotonic() + 30
    submitted = 0

    print("Generating word-count jobs for 30 seconds...", flush=True)

    while time.monotonic() < deadline:
        if db.llen("wordcount:jobs") < 40:
            jobs = [
                json.dumps({"id": str(uuid.uuid4()), "text": text})
                for _ in range(5)
            ]
            db.rpush("wordcount:jobs", *jobs)
            submitted += len(jobs)
        time.sleep(0.05)

    print(f"Stopped after submitting {submitted} jobs.", flush=True)

if __name__ == '__main__':
    main()