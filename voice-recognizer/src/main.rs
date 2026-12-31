//! Writes down Vietnamese speech: raw audio (mono, 16 kHz, 16-bit little
//! endian) on stdin, its words on stdout. Nothing is written when nobody
//! speaks. It works on one recording and ends; backend/voice starts it, with
//! bounds on its time and memory.
//!
//! voice-recognizer <directory with vi.tzf and silero_vad.onnx> [threads]

use std::io::{Read, Write};
use std::path::Path;

fn main() {
    if let Err(problem) = run() {
        eprintln!("voice-recognizer: {problem}");
        std::process::exit(1);
    }
}

fn run() -> Result<(), String> {
    let mut args = std::env::args().skip(1);
    let dir = args.next().ok_or("the directory of the model is missing")?;
    let threads = args.next().map_or(Ok(1), |n| n.parse::<usize>()).map_err(|e| e.to_string())?;
    let mut models = tinyasr::Models::load_file(Path::new(&dir).join("vi.tzf"), Path::new(&dir).join("silero_vad.onnx"))?;
    models.set_threads(threads.clamp(1, 4));

    let mut speech = tinyasr::Transcription::new(&models, "vi", tinyasr::DEFAULT_BEAM)?;
    let mut text = String::new();
    let mut audio = std::io::stdin().lock();
    let mut second = Vec::with_capacity(2 * tinyasr::SAMPLE_RATE as usize);
    loop {
        second.clear();
        let read = audio.by_ref().take(2 * tinyasr::SAMPLE_RATE as u64).read_to_end(&mut second).map_err(|e| e.to_string())?;
        if read == 0 {
            break;
        }
        let samples: Vec<f32> = second.chunks_exact(2).map(|s| i16::from_le_bytes([s[0], s[1]]) as f32 / 32768.0).collect();
        speech.push(&samples);
        write(&mut speech, &mut text);
    }
    speech.finish();
    write(&mut speech, &mut text);
    std::io::stdout().write_all(text.as_bytes()).map_err(|e| e.to_string())
}

/// Adds the words that are certain by now.
fn write(speech: &mut tinyasr::Transcription, text: &mut String) {
    for word in speech.by_ref().flatten() {
        if !text.is_empty() && !word.join {
            text.push(' ');
        }
        text.push_str(&word.text);
    }
}
