import json
import os
import time
import uuid

import redis


def main():
    db = redis.Redis.from_url(os.environ["REDIS_URL"])
    text = "hello world " * 50000

    start = time.monotonic()
    submitted = 0

    print("Generating word-count jobs for 30 seconds...", flush=True)

    while time.monotonic() - start < 30:
        if db.llen("wordcount:jobs") < 40:
            jobs = []

            for i in range(5):
                job = {
                    "id": str(uuid.uuid4()),
                    "text": text
                }

                jobs.append(json.dumps(job))

            db.rpush("wordcount:jobs", *jobs)
            submitted += len(jobs)

        time.sleep(0.05)

    print(f"Stopped after submitting {submitted} jobs.", flush=True)


if __name__ == "__main__":
    main()