import { useState } from "react";

export function Login() {
  const [email, setEmail] = useState("");
  const [error, setError] = useState("");

  async function handleSubmit() {
    const res = await fetch("/login", { method: "POST", body: JSON.stringify({ email }) });
    if (!res.ok) {
      setError("Invalid credentials");
    }
  }

  return <form onSubmit={handleSubmit}>{error}</form>;
}
