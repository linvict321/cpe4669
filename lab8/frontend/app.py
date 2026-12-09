import json
import os
from uuid import uuid4

import redis
from flask import Flask, jsonify, request, render_template

app = Flask(__name__)
app.config["MAX_CONTENT_LENGTH"] = 1_000_000

db = redis.Redis.from_url(
    os.environ["REDIS_URL"],
    decode_responses=True,
)

@app.get("/")
def index():
    return render_template("index.html")

@app.post("/count")
def submit_count():
    body = request.get_json(silent=True)

    if not isinstance(body, dict):
        return jsonify(error="Send a JSON object containing text"), 400

    text = body.get("text")
    if not isinstance(text, str) or not text.strip():
        return jsonify(error="text must be a nonempty string"), 400

    job_id = str(uuid4())
    job = {"id": job_id, "text": text}
    initial_result = {"id": job_id, "status": "queued"}

    # Atomically save the initial status and enqueue the job.
    with db.pipeline(transaction=True) as pipe:
        pipe.set(f"result:{job_id}", json.dumps(initial_result))
        pipe.rpush("wordcount:jobs", json.dumps(job))
        pipe.execute()

    return jsonify(
        id=job_id,
        status="queued",
        result_url=f"/results/{job_id}",
    ), 202


@app.get("/results/<job_id>")
def get_result(job_id):
    result = db.get(f"result:{job_id}")

    if result is None:
        return jsonify(error="Unknown request ID"), 404

    return jsonify(json.loads(result))