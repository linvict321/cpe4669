import json
import time
from collections import Counter
from concurrent.futures import ThreadPoolExecutor, as_completed
from urllib.request import Request, urlopen

BASE_URL = "http://localhost:5000"
JOBS = 100
CONCURRENT_CLIENTS = 8

TEXT = "apple banana apple orange " * 10000
EXPECTED_COUNTS = {
    "apple": 20000,
    "banana": 10000,
    "orange": 10000,
}


def request_json(path, payload=None):
    body = None if payload is None else json.dumps(payload).encode()

    request = Request(
        BASE_URL + path,
        data=body,
        headers={"Content-Type": "application/json"},
    )

    with urlopen(request, timeout=120) as response:
        return json.load(response)


def run_job():
    deadline = time.perf_counter() + 120
    result = request_json("/count", {"text": TEXT})

    # Some requests may finish immediately; others require polling.
    while result.get("status") != "completed":
        if result.get("error") or result.get("status") in {"failed", "error"}:
            raise RuntimeError(str(result))

        if time.perf_counter() >= deadline:
            raise TimeoutError("Job did not finish within the deadline")

        request_id = result["id"]
        time.sleep(0.1)
        result = request_json(f"/results/{request_id}")

    if result.get("counts") != EXPECTED_COUNTS:
        raise ValueError(f"Incorrect counts: {result}")

    if result.get("total_words") != 40000:
        raise ValueError(f"Incorrect total: {result}")

    return result.get("worker", "unknown")


workers = Counter()
errors = []

start = time.perf_counter()

with ThreadPoolExecutor(max_workers=CONCURRENT_CLIENTS) as pool:
    futures = [pool.submit(run_job) for _ in range(JOBS)]

    for future in as_completed(futures):
        try:
            workers[future.result()] += 1
        except Exception as error:
            errors.append(str(error))

elapsed = time.perf_counter() - start
correct = sum(workers.values())

print(f"Execution time: {elapsed:.3f} seconds")
print(f"Correct completed jobs: {correct}/{JOBS}")
print(f"Correct jobs/sec: {correct / elapsed:.3f}")
print("Jobs processed by each worker:")

for worker, count in sorted(workers.items()):
    print(f"  {worker}: {count}")

if errors:
    print(f"FAILED JOBS: {len(errors)}")
    for error in errors[:3]:
        print(f"  {error}")