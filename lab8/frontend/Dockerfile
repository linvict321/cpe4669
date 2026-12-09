# Build an image with the Python 3.12 image
FROM python:3.12-slim

# Set the working directory to `/app`
WORKDIR /app

# Set environment variables used by the `flask` command
# The Flask application lives in app.py.
ENV FLASK_APP=app.py
# Accept connections through the container’s network interfaces
ENV FLASK_RUN_HOST=0.0.0.0

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1

# Copy `requirements.txt`
COPY requirements.txt .

# Install the Python dependencies
RUN pip install --no-cache-dir -r requirements.txt

# Copy the current directory `.` in the project to the workdir `.` 
COPY . .

# Document the intended container port. Actually published within ../compose.yaml though
EXPOSE 5000

# Set the default command for the container to `flask run --debug`
# Start Flask’s development server with debugging and automatic code reloading
CMD ["flask", "run", "--debug"]