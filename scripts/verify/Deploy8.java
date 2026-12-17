import io.camunda.zeebe.process.test.engine.EngineFactory;
import java.nio.file.*;

class Deploy8 {
  public static void main(String[] files) throws Exception {
    var engine = EngineFactory.create();
    engine.start();
    try (var client = engine.createClient()) {
      for (var file : files) {
        String result;
        try {
          var deployment = client.newDeployResourceCommand().addResourceFile(file).requestTimeout(java.time.Duration.ofSeconds(60)).send().join();
          result = "ACCEPTED " + deployment.getProcesses().size();
        } catch (RuntimeException e) {
          Throwable cause = e;
          while (cause.getCause() != null) cause = cause.getCause();
          String msg = cause.toString().replaceAll("\\s+", " ");
          if (!msg.contains("INVALID_ARGUMENT")) throw e;
          result = "REJECTED " + msg;
        }
        System.out.println("DEPLOY " + Path.of(file).getFileName() + " " + result);
      }
    } catch (Exception e) {
      e.printStackTrace();
      System.exit(1);
    } finally {
      engine.stop();
    }
    System.exit(0);
  }
}
