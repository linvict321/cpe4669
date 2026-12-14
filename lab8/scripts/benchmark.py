import json
import time
from concurrent.futures import ThreadPoolExecutor, as_completed
from urllib.request import Request, urlopen

BASE_URL = "http://localhost:5000"
JOBS = 100
CONCURRENT_CLIENTS = 8

text = "apple banana apple orange " * 10000
expected = {"apple": 20000, "banana": 10000, "orange": 10000}

def request_json(path, data=None):
    body = None
    if data is not None:
        body = json.dumps(data).encode()

    request = Request(BASE_URL + path, data=body,
                      headers={"Content-Type": "application/json"})

    with urlopen(request, timeout=120) as response:
        result = json.load(response)
    return result

def run_job():
    start = time.perf_counter()
    result = request_json("/count", {"text": text})

    # wait for job to finish
    while result.get("status") != "completed":
        status = result.get("status")
        if result.get("error") or status in ["failed", "error"]:
            raise RuntimeError(str(result))

        if time.perf_counter() - start >= 120:
            raise TimeoutError("Job took too long")

        request_id = result["id"]
        time.sleep(0.1)
        result = request_json("/results/" + request_id)

    if result.get("counts") != expected:
        raise ValueError("Incorrect word counts")
    if result.get("total_words") != 40000:
        raise ValueError("Incorrect total word count")

    return result.get("worker", "unknown")


workers = {}
errors = []
correct = 0
start = time.perf_counter()

with ThreadPoolExecutor(max_workers=CONCURRENT_CLIENTS) as pool:
    jobs = []
    for i in range(JOBS):
        jobs.append(pool.submit(run_job))

    for job in as_completed(jobs):
        try:
            worker = job.result()
            if worker not in workers:
                workers[worker] = 0
            workers[worker] += 1
            correct += 1
        except Exception as error:
            errors.append(str(error))

elapsed = time.perf_counter() - start
throughput = correct / elapsed

print(f"Execution time: {elapsed:.3f} seconds")
print(f"Correct completed jobs: {correct}/{JOBS}")
print(f"Correct jobs/sec: {throughput:.3f}")
print("Jobs processed by each worker:")
for worker in sorted(workers):
    print(f"  {worker}: {workers[worker]}")

if len(errors) > 0:
    print(f"FAILED JOBS: {len(errors)}")
    for error in errors[:3]:
        print(f"  {error}")