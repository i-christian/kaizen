function populateTimezone() {
  try {
    const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;

    document.querySelectorAll(".user-timezone-input").forEach((input) => {
      if (!input.value) {
        input.value = tz;
      }
    });
  } catch (err) {
    console.warn("Could not determine browser timezone:", err);
  }
}

document.addEventListener("DOMContentLoaded", populateTimezone);
document.addEventListener("htmx:afterSwap", populateTimezone);
