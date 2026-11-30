document.addEventListener("htmx:load", (e) => {
  const root = e.target;

  root.querySelectorAll("[data-password]").forEach((input) => {
    const wrapper = input.closest("section");
    const toggleBtn = wrapper.querySelector("[data-toggle-password]");
    const eye = wrapper.querySelector("[data-eye]");
    const eyeOff = wrapper.querySelector("[data-eye-off]");
    const capsIcon = wrapper.querySelector("[data-capslock]");
    const capsText = wrapper.parentElement.querySelector("[data-capslock-text]");

    toggleBtn.addEventListener("click", () => {
      const isPassword = input.type === "password";

      input.type = isPassword ? "text" : "password";

      eye.classList.toggle("hidden", isPassword);
      eyeOff.classList.toggle("hidden", !isPassword);
    });

    input.addEventListener("keyup", (e) => {
      const capsOn = e.getModifierState("CapsLock");
      capsIcon.classList.toggle("hidden", !capsOn);
      capsText.classList.toggle("hidden", !capsOn);
    });

    input.addEventListener("blur", () => {
      capsIcon.classList.add("hidden");
      capsText.classList.add("hidden");
    });
  });
});

